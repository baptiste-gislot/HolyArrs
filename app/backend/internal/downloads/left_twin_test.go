package downloads

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

// twin enters the client of the first Downloader a second time and switches the
// first entry off, so the next send goes through the new one.
func twin(t *testing.T, w *world, url ...string) int64 {
	t.Helper()
	d := w.downloader(t, 1)
	d.ID, d.Name = 0, "Twin"
	if len(url) > 0 {
		d.URL = url[0]
	}
	w.exec(t, "UPDATE downloaders SET state = 'disabled' WHERE id = 1")
	return w.addDownloader(t, &d)
}

// leftMovie leaves a movie torrent in the Downloader, enters that client twice
// and sends the Release again.
func leftMovie(t *testing.T) (*world, *Manager, int64) {
	t.Helper()
	w, m := setup(t)
	letChange(t, m)
	if err := m.Remove(context.Background(), grabbed(t, w, m), RemoveChoice{InClient: InClientLeave}, luis, "luis"); err != nil {
		t.Fatal(err)
	}
	second := twin(t, w)
	w.exec(t, "UPDATE releases SET state = 'chosen' WHERE id = ?", w.relID)
	w.exec(t, "UPDATE slots SET state = 'chosen', active_download_id = NULL, chosen_release_id = ? WHERE id = ?", w.relID, w.slotID)
	id := grabbed(t, w, m)
	if d := w.download(t, id); d.DownloaderID != second {
		t.Fatalf("sent through Downloader %d, want %d", d.DownloaderID, second)
	}
	return w, m, id
}

// A torrent left under one Downloader entry stays when HolyArrs follows it
// again through another entry of the same client (#3771). The person's own
// Remove still removes it, and ends the mark of both.
func TestLeftTorrentStaysThroughASecondEntry(t *testing.T) {
	for name, want := range map[string]int{"dangerous files: a.exe": 0, "the torrent is dead": 0, "removed by hand": 1} {
		t.Run(name, func(t *testing.T) {
			w, m, id := leftMovie(t)
			if want == 0 {
				failWith(t, w, m, id, name)
			} else {
				if err := m.Remove(context.Background(), id, RemoveChoice{InClient: InClientRemove}, luis, "luis"); err != nil {
					t.Fatal(err)
				}
				var marks int
				if err := w.s.Read().QueryRow("SELECT count(*) FROM dl_items WHERE hidden_at IS NOT NULL").Scan(&marks); err != nil || marks != 0 {
					t.Fatalf("%d marks stay after the person removed it: %v", marks, err)
				}
			}
			if len(w.fake.deleted) != want {
				t.Fatalf("deleted %v, want %d", w.fake.deleted, want)
			}
		})
	}
}

// A mark made in another client does not count: the failed download is still
// cleaned up.
func TestLeftInAnotherClientIsStillCleanedUp(t *testing.T) {
	w, m := setup(t)
	letChange(t, m)
	other := w.addDownloader(t, &domain.Downloader{Name: "Other", Adapter: "qbittorrent", Protocol: "torrent", URL: "http://127.0.0.1:1"})
	if err := m.HideItems(context.Background(), other, []string{hash}); err != nil {
		t.Fatal(err)
	}
	failWith(t, w, m, grabbed(t, w, m), "dangerous files: a.exe")
	if len(w.fake.deleted) != 1 {
		t.Fatalf("deleted %v, want the failed download", w.fake.deleted)
	}
}

// The same for a season pack whose files can't be chosen on the second entry.
func TestLeftPackStaysThroughASecondEntry(t *testing.T) {
	w, m, slots := leftPack(t, "pick")
	second := twin(t, w)
	w.fake.prioFails = true
	id, err := m.Grab(context.Background(), slots[2], w.relID, domain.System)
	if err != nil {
		t.Fatal(err)
	}
	if d := w.download(t, id); d.State != "failed" || d.DownloaderID != second {
		t.Fatalf("download %s on %d", d.State, d.DownloaderID)
	}
	if len(w.fake.deleted) != 0 {
		t.Fatalf("deleted %v", w.fake.deleted)
	}
}

// Nor is it removed when the second send got no clear answer and is taken up
// after a restart.
func TestLeftTorrentStaysAfterARestartMidSend(t *testing.T) {
	fastQbitConfirm(t)
	w, m := setup(t)
	letChange(t, m)
	ctx := context.Background()
	if err := m.Remove(ctx, grabbed(t, w, m), RemoveChoice{InClient: InClientLeave}, luis, "luis"); err != nil {
		t.Fatal(err)
	}
	second := twin(t, w)
	var down atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if down.Load() && (r.URL.Path == "/api/v2/torrents/info" || r.URL.Path == "/api/v2/torrents/add") {
			rw.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.fake.ServeHTTP(rw, r)
	}))
	t.Cleanup(s.Close)
	w.exec(t, "UPDATE downloaders SET url = ?", s.URL)
	w.exec(t, "UPDATE releases SET state = 'chosen' WHERE id = ?", w.relID)
	w.exec(t, "UPDATE slots SET state = 'chosen', active_download_id = NULL, chosen_release_id = ? WHERE id = ?", w.relID, w.slotID)
	down.Store(true)
	if _, err := m.Grab(ctx, w.slotID, w.relID, domain.System); !errors.Is(err, ErrUncertain) {
		t.Fatalf("send: %v, want an unknown outcome", err)
	}
	dir := w.s.Dir()
	if err := w.s.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	if w.s, err = database.Open(dir, database.Options{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.s.Close() })
	m = &Manager{Store: w.s, Engine: m.Engine, Now: w.now, Link: m.Link}
	down.Store(false)
	id := grabbed(t, w, m)
	if d := w.download(t, id); d.DownloaderID != second {
		t.Fatalf("taken up on Downloader %d, want %d", d.DownloaderID, second)
	}
	failWith(t, w, m, id, "dangerous files: a.exe")
	if len(w.fake.deleted) != 0 {
		t.Fatalf("deleted %v", w.fake.deleted)
	}
}

// A refused import of a torrent left there says it stays, not that seeding
// will remove it.
func TestRefusedImportOfALeftTorrentSaysLeft(t *testing.T) {
	w, m, id, eng := refusedSeeding(t, Job{Detail: "uploading", Ratio: 2})
	if err := m.HideItems(context.Background(), 1, []string{w.download(t, id).ExternalID}); err != nil {
		t.Fatal(err)
	}
	if err := m.Discard(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	m.cleanSeeded(context.Background())
	if len(eng.removed) != 0 {
		t.Fatalf("removed %v", eng.removed)
	}
	if got := lastSummary(t, w, "download_changed", id); !strings.HasPrefix(got, "Left in ") {
		t.Fatalf("History says %q", got)
	}
}

// A plugin with its own download type keeps one left there too.
func TestClearFinishedKeepsALeftPluginDownload(t *testing.T) {
	w, m, id, spy := ownTypeDownload(t)
	if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
		return hideItem(tx, w.download(t, id).DownloaderID, "slsk-1", database.FormatTime(w.now()))
	}); err != nil {
		t.Fatal(err)
	}
	m.ClearFinished(context.Background(), id)
	if len(spy.removed) != 0 {
		t.Fatalf("removed %v", spy.removed)
	}
}

// sendAgain has the Release of the first card picked and sent once more.
func sendAgain(t *testing.T, w *world, m *Manager) int64 {
	t.Helper()
	w.exec(t, "UPDATE releases SET state = 'chosen' WHERE id = ?", w.relID)
	w.exec(t, "UPDATE slots SET state = 'chosen', active_download_id = NULL, chosen_release_id = ? WHERE id = ?", w.relID, w.slotID)
	return grabbed(t, w, m)
}

// Clearing the record of a Downloader entry that was removed touches nothing
// in the client, so the mark on another entry stays.
func TestLeftMarkStaysWhenARemovedEntrysRecordIsCleared(t *testing.T) {
	for name, choice := range map[string]string{"leave": InClientLeave, "remove": InClientRemove} {
		t.Run(name, func(t *testing.T) {
			w, m := setup(t)
			letChange(t, m)
			ctx := context.Background()
			old := grabbed(t, w, m)
			w.exec(t, "UPDATE downloads SET state = 'finished' WHERE id = ?", old)
			w.exec(t, "UPDATE slots SET state = 'in_library', active_download_id = NULL")
			// The first entry is removed, and the torrent is left under the second.
			second := twin(t, w)
			w.exec(t, "UPDATE downloaders SET removed = 1 WHERE id = 1")
			if err := m.HideItems(ctx, second, []string{hash}); err != nil {
				t.Fatal(err)
			}
			if err := m.Remove(ctx, old, RemoveChoice{InClient: choice}, luis, "luis"); err != nil {
				t.Fatal(err)
			}
			failWith(t, w, m, sendAgain(t, w, m), "dangerous files: a.exe")
			if len(w.fake.deleted) != 0 {
				t.Fatalf("deleted %v", w.fake.deleted)
			}
		})
	}
}

// A first entry that was removed from HolyArrs still counts.
func TestLeftTorrentStaysWhenTheFirstEntryWasRemoved(t *testing.T) {
	w, m, id := leftMovie(t)
	w.exec(t, "UPDATE downloaders SET removed = 1 WHERE id = 1")
	failWith(t, w, m, id, "dangerous files: a.exe")
	if len(w.fake.deleted) != 0 {
		t.Fatalf("deleted %v", w.fake.deleted)
	}
}

// One client entered by two addresses gives the same added time under both:
// the left torrent stays, one added again does not, and the person's own
// Remove still removes it, also before the torrent was read at that address.
func TestLeftTorrentStaysThroughASecondAddress(t *testing.T) {
	for name, want := range map[string]int{"fails": 0, "added again": 1, "removed by hand": 1} {
		t.Run(name, func(t *testing.T) {
			w, m := setup(t)
			letChange(t, m)
			ctx := context.Background()
			first := grabbed(t, w, m)
			w.fake.torrents[hash]["added_on"] = 1700000000
			if err := m.Remove(ctx, first, RemoveChoice{InClient: InClientLeave}, luis, "luis"); err != nil {
				t.Fatal(err)
			}
			w.exec(t, "UPDATE dl_items SET added_at = 1700000000") // what the reader had stored
			twin(t, w, strings.Replace(w.downloader(t, 1).URL, "127.0.0.1", "localhost", 1))
			id := sendAgain(t, w, m)
			if name == "added again" {
				w.fake.torrents[hash]["added_on"] = 1900000000
			}
			if name == "removed by hand" {
				if err := m.Remove(ctx, id, RemoveChoice{InClient: InClientRemove}, luis, "luis"); err != nil {
					t.Fatal(err)
				}
			} else {
				failWith(t, w, m, id, "dangerous files: a.exe")
			}
			if len(w.fake.deleted) != want {
				t.Fatalf("deleted %v, want %d", w.fake.deleted, want)
			}
		})
	}
}

// A mark made before the torrent was read holds for the torrent that was there
// then, not for one added afterwards.
func TestLeftBareMarkDoesNotKeepALaterTorrent(t *testing.T) {
	w, m, id := leftMovie(t)
	w.exec(t, "UPDATE dl_items SET added_at = 0 WHERE hidden_at IS NOT NULL")
	w.fake.torrents[hash]["added_on"] = 1900000000
	failWith(t, w, m, id, "dangerous files: a.exe")
	if len(w.fake.deleted) != 1 {
		t.Fatalf("deleted %v, want the failed download", w.fake.deleted)
	}
}

// One missed answer while a refused import is looked at never skips the
// seeding goal: the client is asked once.
func TestRefusedImportWithOneMissedAnswerKeepsSeeding(t *testing.T) {
	w, m, id, eng := refusedSeeding(t, Job{Detail: "uploading", Ratio: 2})
	if err := m.HideItems(context.Background(), 1, []string{w.download(t, id).ExternalID}); err != nil {
		t.Fatal(err)
	}
	w.exec(t, "UPDATE dl_items SET added_at = 1 WHERE hidden_at IS NOT NULL") // an old mark
	asked := 0
	m.Engine = func(domain.Downloader) (Engine, error) { return &missOnce{Engine: eng, asked: &asked}, nil }
	m.Forget(w.download(t, id).DownloaderID)
	if err := m.Discard(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if len(eng.removed) != 0 || asked != 1 {
		t.Fatalf("removed %v after asking %d times", eng.removed, asked)
	}
}

// missOnce does not answer the first look at a job; later ones name a torrent
// added after the mark.
type missOnce struct {
	Engine
	asked *int
}

func (e *missOnce) Get(context.Context, string) (Job, error) {
	if *e.asked++; *e.asked == 1 {
		return Job{}, errDownloaderUnavailable
	}
	return Job{AddedAt: 100}, nil
}

// The same when the mark sits on the removed entry itself, and the client is
// entered again as a new Downloader.
func TestLeftMarkOfARemovedEntryOutlivesItsRecord(t *testing.T) {
	for name, choice := range map[string]string{"leave": InClientLeave, "remove": InClientRemove} {
		t.Run(name, func(t *testing.T) {
			w, m := setup(t)
			letChange(t, m)
			ctx := context.Background()
			if err := m.Remove(ctx, grabbed(t, w, m), RemoveChoice{InClient: InClientLeave}, luis, "luis"); err != nil {
				t.Fatal(err)
			}
			old := sendAgain(t, w, m)
			w.exec(t, "UPDATE downloads SET state = 'finished' WHERE id = ?", old)
			w.exec(t, "UPDATE slots SET state = 'in_library', active_download_id = NULL")
			w.exec(t, "UPDATE downloaders SET removed = 1")
			if err := m.Remove(ctx, old, RemoveChoice{InClient: choice}, luis, "luis"); err != nil {
				t.Fatal(err)
			}
			twin(t, w)
			w.exec(t, "UPDATE downloaders SET removed = 0 WHERE name = 'Twin'")
			failWith(t, w, m, sendAgain(t, w, m), "dangerous files: a.exe")
			if len(w.fake.deleted) != 0 {
				t.Fatalf("deleted %v", w.fake.deleted)
			}
		})
	}
}

// A client whose clock is ahead does not make a torrent left before it was
// read look added later; one added a day later still is.
func TestLeftBareMarkAllowsAClockAhead(t *testing.T) {
	for name, c := range map[string]struct {
		later time.Duration
		want  int
	}{"five minutes ahead": {5 * time.Minute, 0}, "a day later": {24 * time.Hour, 1}} {
		t.Run(name, func(t *testing.T) {
			w, m, id := leftMovie(t)
			w.exec(t, "UPDATE dl_items SET added_at = 0, hidden_at = ? WHERE hidden_at IS NOT NULL", database.FormatTime(w.now()))
			w.fake.torrents[hash]["added_on"] = w.now().Add(c.later).Unix()
			failWith(t, w, m, id, "dangerous files: a.exe")
			if len(w.fake.deleted) != c.want {
				t.Fatalf("deleted %v, want %d", w.fake.deleted, c.want)
			}
		})
	}
}

// The later try of the person's own Remove asks the mark, since it also serves
// the seeding rules: under a second address the torrent stays, and it says so.
func TestLeftLaterTryUnderASecondAddressSaysLeft(t *testing.T) {
	w, m := setup(t)
	letChange(t, m)
	var down atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if down.Load() && r.URL.Path == "/api/v2/torrents/delete" {
			rw.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.fake.ServeHTTP(rw, r)
	}))
	t.Cleanup(s.Close)
	w.exec(t, "UPDATE downloaders SET url = ?", s.URL)
	ctx := context.Background()
	first := grabbed(t, w, m)
	w.fake.torrents[hash]["added_on"] = 1700000000
	if err := m.Remove(ctx, first, RemoveChoice{InClient: InClientLeave}, luis, "luis"); err != nil {
		t.Fatal(err)
	}
	w.exec(t, "UPDATE dl_items SET added_at = 1700000000") // what the reader had stored
	twin(t, w, strings.Replace(s.URL, "127.0.0.1", "localhost", 1))
	id := sendAgain(t, w, m)
	down.Store(true)
	if err := m.Remove(ctx, id, RemoveChoice{InClient: InClientRemove}, luis, "luis"); err != nil {
		t.Fatal(err)
	}
	down.Store(false)
	laterChecks(w, m)
	if removal, _ := waits(t, m, id); removal != nil || len(w.fake.deleted) != 0 {
		t.Fatalf("waiting %v, deleted %v", removal, w.fake.deleted)
	}
	if got := lastSummary(t, w, "download_changed", id); !strings.HasPrefix(got, "Left in ") {
		t.Fatalf("History says %q", got)
	}
}

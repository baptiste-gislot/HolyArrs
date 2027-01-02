package downloads

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/sources"
)

// failWith ends a Download the way the sync does when it goes wrong.
func failWith(t *testing.T, w *world, m *Manager, id int64, reason string) {
	t.Helper()
	d := w.download(t, id)
	next := d
	next.State, next.StateReason = "failed", &reason
	if !m.failed(context.Background(), w.downloader(t, d.DownloaderID), d, next, m.settings(context.Background()), domain.System) {
		t.Fatal("the download had already ended")
	}
}

// leftPack grabs the season pack, leaves it in the Downloader with only its
// first two episodes switched on, and has episode 3 chosen for it again.
func leftPack(t *testing.T, how string) (*world, *Manager, []int64) {
	t.Helper()
	w, m, slots := packWindowWorld(t, true)
	ctx := context.Background()
	id, err := m.Grab(ctx, w.slotID, w.relID, domain.System)
	if err != nil {
		t.Fatal(err)
	}
	w.fake.set(hash, map[string]any{"name": "Lab.Show.S01.1080p", "category": "holyarrs", "state": "downloading", "progress": 0.2, "added_on": 1700000000})
	for i := 2; i < 5; i++ {
		w.fake.files[hash][i]["priority"] = 0
	}
	if err := m.Remove(ctx, id, RemoveChoice{InClient: InClientLeave}, luis, "luis"); err != nil {
		t.Fatal(err)
	}
	if how == "pick" {
		if _, err := (&sources.Searcher{Store: w.s}).Choose(ctx, w.relID, slots[2], true, luis); err != nil {
			t.Fatal(err)
		}
	} else { // what a search writes when it takes the Release itself
		w.exec(t, "UPDATE releases SET state = 'chosen' WHERE id = ?", w.relID)
		w.exec(t, "UPDATE slots SET state = 'chosen', chosen_release_id = ? WHERE id = ?", w.relID, slots[2])
	}
	w.fake.steps = nil
	return w, m, slots
}

// A season pack a person left in the Downloader is never removed when it is
// sent again and choosing its files fails (#3771), also when qBittorrent did
// not answer the first look and then says it has the torrent, or nothing clear.
func TestPackLeftThereIsNeverRemovedWhenSentAgain(t *testing.T) {
	fastQbitConfirm(t)
	for _, how := range []string{"pick", "search"} {
		for _, add := range []string{"found", "conflict", "fails", "error", "ok"} {
			t.Run(how+" "+add, func(t *testing.T) {
				w, m, slots := leftPack(t, how)
				w.fake.prioFails = true
				if add != "found" {
					var asked atomic.Bool
					s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
						if r.URL.Path == "/api/v2/torrents/info" && !asked.Load() {
							rw.WriteHeader(http.StatusServiceUnavailable)
							return
						}
						if r.URL.Path == "/api/v2/torrents/add" {
							asked.Store(true)
							switch add {
							case "conflict":
								rw.WriteHeader(http.StatusConflict)
							case "error":
								rw.WriteHeader(http.StatusServiceUnavailable)
							case "fails":
								_, _ = rw.Write([]byte("Fails."))
							default:
								_, _ = rw.Write([]byte("Ok."))
							}
							return
						}
						w.fake.ServeHTTP(rw, r)
					}))
					defer s.Close()
					w.exec(t, "UPDATE downloaders SET url = ?", s.URL)
				}
				id, err := m.Grab(context.Background(), slots[2], w.relID, domain.System)
				if err != nil {
					t.Fatal(err)
				}
				if d := w.download(t, id); d.State != "failed" {
					t.Fatalf("download %s, want failed: the files were never asked for", d.State)
				}
				if len(w.fake.deleted) != 0 {
					t.Fatalf("deleted %v", w.fake.deleted)
				}
			})
		}
	}
}

// Sent again, a left pack gets the missing episode switched on and keeps every
// file it had; it is not stopped on the way.
func TestPackLeftThereOnlyGetsTheMissingFile(t *testing.T) {
	w, m, slots := leftPack(t, "pick")
	id, err := m.Grab(context.Background(), slots[2], w.relID, domain.System)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"prio 2=1", "start " + hash}; !slices.Equal(w.fake.steps, want) {
		t.Fatalf("steps %v, want %v", w.fake.steps, want)
	}
	if d := w.download(t, id); len(d.PackFiles) != 4 || !d.PackFiles[2].On || d.PackFiles[3].On {
		t.Fatalf("pack %+v", d.PackFiles)
	}
}

// Followed again, a left torrent stays whatever ends the new download, and a
// second time too. Only the person's own Remove, or a torrent added after they
// left the old one, ends that.
func TestLeftTorrentFollowedAgainIsNeverRemovedByItself(t *testing.T) {
	for _, reason := range []string{"dangerous files: a.exe", "the torrent is dead", StallPrefix + "no progress", clientSaysPrefix + "an error"} {
		for _, then := range []string{"fails", "fails twice", "removed by hand", "added later"} {
			t.Run(fmt.Sprintf("%s %s", reason, then), func(t *testing.T) {
				w, m := setup(t)
				letChange(t, m)
				ctx := context.Background()
				again := func(id int64) int64 {
					t.Helper()
					if id > 0 {
						if err := m.Remove(ctx, id, RemoveChoice{InClient: InClientLeave}, luis, "luis"); err != nil {
							t.Fatal(err)
						}
					}
					w.exec(t, "UPDATE releases SET state = 'chosen' WHERE id = ?", w.relID)
					w.exec(t, "UPDATE slots SET state = 'chosen', active_download_id = NULL, chosen_release_id = ? WHERE id = ?", w.relID, w.slotID)
					id, err := m.Grab(ctx, w.slotID, w.relID, domain.System)
					if err != nil {
						t.Fatal(err)
					}
					return id
				}
				id := again(grabbed(t, w, m))
				want := 0
				switch then {
				case "fails twice":
					failWith(t, w, m, id, reason)
					id = again(0)
				case "added later":
					w.exec(t, "UPDATE dl_items SET added_at = 1700000000") // what the reader had stored
					w.fake.torrents[hash]["added_on"] = 1700000001
					want = 1
				case "removed by hand":
					want = 1
					if err := m.Remove(ctx, id, RemoveChoice{InClient: InClientRemove}, luis, "luis"); err != nil {
						t.Fatal(err)
					}
				}
				if then != "removed by hand" {
					failWith(t, w, m, id, reason)
				}
				if len(w.fake.deleted) != want {
					t.Fatalf("deleted %v, want %d", w.fake.deleted, want)
				}
				if then == "fails" {
					if got := lastSummary(t, w, "download_changed", id); !strings.HasPrefix(got, "Left in ") || !strings.HasSuffix(got, "Leave it there was chosen for it") {
						t.Fatalf("History says %q", got)
					}
				}
			})
		}
	}
}

// Nor do the seeding rules remove it once it was imported.
func TestLeftTorrentStaysAfterSeeding(t *testing.T) {
	_, m, _, eng := seededDownload(t, "qbittorrent", `{"delete_files":true}`, Job{Detail: "stoppedUP", Ratio: 0.3})
	if err := m.HideItems(context.Background(), 1, []string{hash}); err != nil {
		t.Fatal(err)
	}
	m.cleanSeeded(context.Background())
	if len(eng.removed) != 0 {
		t.Fatalf("removed %v", eng.removed)
	}
}

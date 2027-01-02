package downloads

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

// A torrent already in the client that HolyArrs never added is followed, but
// never removed by HolyArrs, whatever its category (#3775).
func TestOtherAppTorrentIsNeverRemoved(t *testing.T) {
	for _, category := range []string{"radarr", "holyarrs", ""} {
		t.Run(category, func(t *testing.T) {
			w, m := setup(t)
			letChange(t, m)
			w.fake.set(hash, map[string]any{"name": "x", "category": category, "state": "downloading", "progress": 0.2, "added_on": 1700000000})
			id, err := m.Grab(context.Background(), w.slotID, w.relID, luis)
			if err != nil {
				t.Fatal(err)
			}
			failWith(t, w, m, id, "dangerous files: a.exe")
			if len(w.fake.deleted) != 0 {
				t.Fatalf("another app's torrent was removed: %v", w.fake.deleted)
			}
			if got := lastSummary(t, w, "download_changed", id); !strings.HasPrefix(got, "Left in ") {
				t.Fatalf("History says %q", got)
			}
		})
	}
}

// A person's own Remove still takes it out.
func TestOtherAppTorrentRemovedByHand(t *testing.T) {
	w, m := setup(t)
	letChange(t, m)
	w.fake.set(hash, map[string]any{"name": "x", "category": "radarr", "state": "downloading", "progress": 0.2, "added_on": 1700000000})
	ctx := context.Background()
	id, err := m.Grab(ctx, w.slotID, w.relID, luis)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(ctx, id, RemoveChoice{InClient: InClientRemove, DeleteFiles: true}, luis, "luis"); err != nil {
		t.Fatal(err)
	}
	if len(w.fake.deleted) != 1 {
		t.Fatalf("the person's Remove did nothing: %v", w.fake.deleted)
	}
}

// HolyArrs's own torrent, still there when its Release is sent again, is
// cleaned up as before; one added again later by another app is not.
func TestOwnTorrentSentAgainIsStillCleanedUp(t *testing.T) {
	for _, tc := range []struct {
		name  string
		later int64 // added this long after our first send
		want  int
	}{{"ours", 5, 1}, {"added again by another app", 100000, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			w, m := setup(t)
			letChange(t, m)
			ctx := context.Background()
			first, err := m.Grab(ctx, w.slotID, w.relID, luis)
			if err != nil {
				t.Fatal(err)
			}
			w.exec(t, "UPDATE downloads SET state = 'cleaned'")
			w.exec(t, "UPDATE releases SET state = 'chosen' WHERE id = ?", w.relID)
			w.exec(t, "UPDATE slots SET state = 'chosen', chosen_release_id = ?, active_download_id = NULL WHERE id = ?", w.relID, w.slotID)
			w.fake.set(hash, map[string]any{"name": "x", "category": "holyarrs", "state": "downloading", "progress": 0.2, "added_on": w.download(t, first).CreatedAt.Unix() + tc.later})
			id, err := m.Grab(ctx, w.slotID, w.relID, luis)
			if err != nil {
				t.Fatal(err)
			}
			failWith(t, w, m, id, "dangerous files: a.exe")
			if len(w.fake.deleted) != tc.want {
				t.Fatalf("deleted %v, want %d", w.fake.deleted, tc.want)
			}
		})
	}
}

// Every torrent client says "not there" in a way the send reads, so a new send
// is HolyArrs's own and still cleaned up.
func TestNewSendIsNotTakenAsAnothers(t *testing.T) {
	for _, e := range resendEngines {
		t.Run(e.name, func(t *testing.T) {
			w, m, _, _ := resendRig(t, e.harness)
			if _, err := m.Grab(context.Background(), w.slotID, w.relID, luis); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := w.s.Read().QueryRow("SELECT count(*) FROM dl_items WHERE hidden_at IS NOT NULL").Scan(&n); err != nil || n != 0 {
				t.Fatalf("marked %d %v", n, err)
			}
		})
	}
}

// A first look that got no answer and then a plain add: HolyArrs's own torrent
// (added now) is cleaned up, one that was there already is not. Also when the
// add's answer was lost and the send is found again.
func TestUnsureSendIsToldApartByItsAddedTime(t *testing.T) {
	fastQbitConfirm(t)
	for _, tc := range []struct {
		name, add string
		old       bool
		want      int
	}{{"ok, new", "ok", false, 1}, {"ok, old", "ok", true, 0}, {"lost, new", "lost", false, 1}, {"lost, old", "lost", true, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			w, m := setup(t)
			letChange(t, m)
			added := w.now().Unix() + 2
			if tc.old {
				added = 1700000000
			}
			put := func() {
				w.fake.set(hash, map[string]any{"name": "x", "category": "holyarrs", "state": "downloading", "progress": 0.2, "added_on": added})
			}
			if tc.old {
				put()
			}
			down := true
			s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/v2/torrents/info" && down:
					rw.WriteHeader(http.StatusServiceUnavailable)
				case r.URL.Path == "/api/v2/torrents/add":
					down = tc.add == "lost"
					put()
					if down {
						rw.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					_, _ = rw.Write([]byte("Ok."))
				default:
					w.fake.ServeHTTP(rw, r)
				}
			}))
			defer s.Close()
			w.exec(t, "UPDATE downloaders SET url = ?", s.URL)
			ctx := context.Background()
			id, err := m.Grab(ctx, w.slotID, w.relID, luis)
			if tc.add == "lost" {
				if err == nil {
					t.Fatal("the first send should not be confirmed")
				}
				down = false
				id, err = m.Grab(ctx, w.slotID, w.relID, luis)
			}
			if err != nil {
				t.Fatal(err)
			}
			failWith(t, w, m, id, "dangerous files: a.exe")
			if len(w.fake.deleted) != tc.want {
				t.Fatalf("deleted %v, want %d", w.fake.deleted, tc.want)
			}
		})
	}
}

// A stopped pack HolyArrs has no record of may be anyone's: it is started, and
// none of its files is switched off.
func TestUnknownStoppedPackKeepsItsFiles(t *testing.T) {
	w, m, _ := packWindowWorld(t, true)
	w.fake.set(hash, map[string]any{"name": "Lab.Show.S01.1080p", "category": "holyarrs", "state": "stoppedDL", "save_path": "/data/downloads/complete", "size": 4010})
	if _, err := m.Grab(context.Background(), w.slotID, w.relID, luis); err != nil {
		t.Fatal(err)
	}
	if want := []string{"start " + hash}; !slices.Equal(w.fake.steps, want) {
		t.Fatalf("steps %v, want %v", w.fake.steps, want)
	}
}

// The first look not answered and the add answered "already there": still not ours.
func TestOtherAppTorrentFoundByARefusedAdd(t *testing.T) {
	fastQbitConfirm(t)
	for _, add := range []string{"conflict", "fails", "error"} {
		t.Run(add, func(t *testing.T) {
			w, m := setup(t)
			letChange(t, m)
			w.fake.set(hash, map[string]any{"name": "x", "category": "holyarrs", "state": "downloading", "progress": 0.2, "added_on": 1700000000})
			asked := false
			s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/v2/torrents/info" && !asked:
					rw.WriteHeader(http.StatusServiceUnavailable)
				case r.URL.Path == "/api/v2/torrents/add":
					asked = true
					switch add {
					case "conflict":
						rw.WriteHeader(http.StatusConflict)
					case "fails":
						_, _ = rw.Write([]byte("Fails."))
					default:
						rw.WriteHeader(http.StatusServiceUnavailable)
					}
				default:
					w.fake.ServeHTTP(rw, r)
				}
			}))
			defer s.Close()
			w.exec(t, "UPDATE downloaders SET url = ?", s.URL)
			id, err := m.Grab(context.Background(), w.slotID, w.relID, luis)
			if err != nil {
				t.Fatal(err)
			}
			failWith(t, w, m, id, "dangerous files: a.exe")
			if len(w.fake.deleted) != 0 {
				t.Fatalf("another app's torrent was removed: %v", w.fake.deleted)
			}
		})
	}
}

// chooseAgain ends the Download and has the same Release chosen for the Slot.
func chooseAgain(t *testing.T, w *world) {
	t.Helper()
	w.exec(t, "UPDATE downloads SET state = 'cleaned'")
	w.exec(t, "UPDATE releases SET state = 'chosen' WHERE id = ?", w.relID)
	w.exec(t, "UPDATE slots SET state = 'chosen', chosen_release_id = ?, active_download_id = NULL WHERE id = ?", w.relID, w.slotID)
}

func putTorrent(w *world, category string, added int64) {
	w.fake.set(hash, map[string]any{"name": "x", "category": category, "state": "downloading", "progress": 0.2, "added_on": added})
}

// Another app's torrent in the other torrent clients stays too, whether the
// Release names its hash or not.
func TestOtherAppTorrentStaysInEveryClient(t *testing.T) {
	for _, e := range resendEngines {
		for _, known := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, hash known %v", e.name, known), func(t *testing.T) {
				w, m, c, _ := resendRig(t, e.harness)
				letChange(t, m)
				ctx := context.Background()
				c.release.SavePath = m.SavePath
				if _, err := c.engine.Add(ctx, c.release); err != nil {
					t.Fatal(err)
				}
				if !known {
					w.exec(t, "UPDATE releases SET info_hash = NULL")
				}
				id, err := m.Grab(ctx, w.slotID, w.relID, luis)
				if err != nil {
					t.Fatal(err)
				}
				ext := w.download(t, id).ExternalID
				failWith(t, w, m, id, "dangerous files: a.exe")
				if _, err := c.engine.Get(ctx, ext); err != nil {
					t.Fatalf("another app's torrent was removed: %v", err)
				}
			})
		}
	}
}

// Seeding being over removes HolyArrs's own torrent and leaves another's.
func TestOtherAppTorrentStaysAfterSeeding(t *testing.T) {
	for _, foreign := range []bool{true, false} {
		t.Run(fmt.Sprint("another's ", foreign), func(t *testing.T) {
			w, m, id, eng := seededDownload(t, "qbittorrent", `{"ratio":1,"delete_files":true}`,
				Job{Detail: "stoppedUP", Ratio: 2, AddedAt: 1700000000})
			ctx := context.Background()
			if foreign {
				d := w.download(t, id)
				w.exec(t, "UPDATE downloads SET created_at = '2025-01-01T00:00:00.000Z'") // no send of ours near the added time
				if err := m.keepOthers(ctx, eng, w.downloader(t, d.DownloaderID), d.ExternalID, Job{}, time.Time{}); err != nil {
					t.Fatal(err)
				}
			}
			m.cleanSeeded(ctx)
			if removed := len(eng.removed) > 0; removed == foreign {
				t.Fatalf("removed %v", eng.removed)
			}
		})
	}
}

// A Download row that is sent again keeps when it was first made; the new send
// is still on record, so the torrent stays HolyArrs's own.
func TestOwnTorrentOfAnOldRowIsStillCleanedUp(t *testing.T) {
	w, m := setup(t)
	letChange(t, m)
	ctx := context.Background()
	if _, err := m.Grab(ctx, w.slotID, w.relID, luis); err != nil {
		t.Fatal(err)
	}
	w.exec(t, "UPDATE downloads SET created_at = ?", database.FormatTime(time.Now().AddDate(0, -2, 0)))
	chooseAgain(t, w)
	w.fake.drop(hash)
	if _, err := m.Grab(ctx, w.slotID, w.relID, luis); err != nil { // added anew
		t.Fatal(err)
	}
	putTorrent(w, "holyarrs", time.Now().Unix())
	chooseAgain(t, w)
	id, err := m.Grab(ctx, w.slotID, w.relID, luis)
	if err != nil {
		t.Fatal(err)
	}
	failWith(t, w, m, id, "dangerous files: a.exe")
	if len(w.fake.deleted) != 1 {
		t.Fatalf("HolyArrs's own torrent was left: %v", w.fake.deleted)
	}
}

// A send that was turned down added nothing: another app's torrent that arrives
// right after it stays.
func TestRefusedSendDoesNotMakeATorrentOurs(t *testing.T) {
	w, m := setup(t)
	letChange(t, m)
	ctx := context.Background()
	w.fake.addConflict = true
	if _, err := m.Grab(ctx, w.slotID, w.relID, luis); err == nil {
		t.Fatal("the send should be turned down")
	}
	w.fake.addConflict = false
	putTorrent(w, "holyarrs", time.Now().Unix())
	id, err := m.Grab(ctx, w.slotID, w.relID, luis)
	if err != nil {
		t.Fatal(err)
	}
	failWith(t, w, m, id, "dangerous files: a.exe")
	if len(w.fake.deleted) != 0 {
		t.Fatalf("another app's torrent was removed: %v", w.fake.deleted)
	}
}

// The same torrent sent again by a followed group, or by hand, while it is
// followed does not end the mark.
func TestFollowedOtherAppTorrentKeepsItsMark(t *testing.T) {
	w, m := setup(t)
	letChange(t, m)
	ctx := context.Background()
	putTorrent(w, "radarr", 1700000000)
	id, err := m.Grab(ctx, w.slotID, w.relID, luis)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SendOutside(ctx, 1, "torrent", "x", "magnet:?xt=urn:btih:"+hash, hash, domain.Source{AllowLocal: true}); err != nil {
		t.Fatal(err)
	}
	failWith(t, w, m, id, "dangerous files: a.exe")
	if len(w.fake.deleted) != 0 {
		t.Fatalf("another app's torrent was removed: %v", w.fake.deleted)
	}
}

// Transmission and Deluge say when a torrent was added, under both spellings.
func TestTransmissionAndDelugeReadTheAddedTime(t *testing.T) {
	for _, raw := range []string{`{"added_date":1700000000}`, `{"addedDate":1700000000}`} {
		var v any
		var got transmissionTorrent
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(transmissionModern(v))
		if err := json.Unmarshal(b, &got); err != nil || got.job("").AddedAt != 1700000000 {
			t.Fatalf("%s: %v %d", raw, err, got.job("").AddedAt)
		}
	}
	var d delugeTorrent
	if err := json.Unmarshal([]byte(`{"time_added":1700000000.5}`), &d); err != nil || d.TimeAdded < 1700000000 || !slices.Contains(delugeStatusKeys, "time_added") {
		t.Fatalf("%v %v", err, d.TimeAdded)
	}
}

// addedEngine is a stand-in that says when its torrent was added.
type addedEngine struct {
	Engine
	at int64
}

func (a addedEngine) Get(ctx context.Context, id string) (Job, error) {
	j, err := a.Engine.Get(ctx, id)
	j.AddedAt = a.at
	return j, err
}

// With an added time, HolyArrs's own torrent picked twice on Transmission and
// Deluge is still removed after a failure.
func TestOwnTorrentPickedTwiceWithAnAddedTime(t *testing.T) {
	for _, e := range resendEngines[:2] {
		t.Run(e.name, func(t *testing.T) {
			w, m, c, _ := resendRig(t, e.harness)
			letChange(t, m)
			ctx := context.Background()
			at := time.Now().Unix()
			m.Engine = func(domain.Downloader) (Engine, error) { return addedEngine{c.engine, at}, nil }
			if _, err := m.Grab(ctx, w.slotID, w.relID, luis); err != nil {
				t.Fatal(err)
			}
			chooseAgain(t, w)
			id, err := m.Grab(ctx, w.slotID, w.relID, luis)
			if err != nil {
				t.Fatal(err)
			}
			ext := w.download(t, id).ExternalID
			failWith(t, w, m, id, "dangerous files: a.exe")
			if _, err := c.engine.Get(ctx, ext); err == nil {
				t.Fatal("HolyArrs's own torrent was left behind")
			}
		})
	}
}

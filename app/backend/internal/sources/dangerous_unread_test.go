package sources

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// A Release whose files were a program before is not picked again, and a search
// or feed check that cannot read which ones were fails and picks nothing.
func TestSearchStopsWhenDangerousCannotBeRead(t *testing.T) {
	const episode, pack = "Copper.Valley.S01E02.1080p.WEB-DL.H.264-QUILL", "Copper.Valley.S01.1080p.WEB-DL.H.264-QUILL"
	const album = "Velvet Cartography - Low Tide Atlas (2019) [FLAC]"
	type search func(*testing.T, *Searcher) domain.Job
	show := func(name string, run func(*testing.T, showFix, *Searcher) domain.Job) func(*testing.T) (fixture, string, search) {
		return func(t *testing.T) (fixture, string, search) {
			ts := &tvServer{answer: func(url.Values) []string { return []string{name} }}
			f := seedShow(t, ts.start(t), nil)
			return f.fixture, name, func(t *testing.T, sr *Searcher) domain.Job { return run(t, f, sr) }
		}
	}
	for name, seeded := range map[string]func(*testing.T) (fixture, string, search){
		"movie": func(t *testing.T) (fixture, string, search) {
			ts := &tvServer{answer: func(url.Values) []string { return []string{web1080} }}
			f := seed(t, ts.start(t))
			return f, web1080, func(t *testing.T, sr *Searcher) domain.Job {
				return runKind(t, f, sr, jobs.KindSearchSlot, &domain.Subject{Type: "slot", ID: f.slotID}, nil)
			}
		},
		"episode": show(episode, func(t *testing.T, f showFix, sr *Searcher) domain.Job {
			return runKind(t, f.fixture, sr, jobs.KindSearchSlot, &domain.Subject{Type: "slot", ID: f.slots["S01E02"]}, nil)
		}),
		"season": show(pack, func(t *testing.T, f showFix, sr *Searcher) domain.Job {
			return runKind(t, f.fixture, sr, jobs.KindSearchSeason, &domain.Subject{Type: "part", ID: f.parts[1]}, map[string]any{"version_id": f.verID})
		}),
		"album": func(t *testing.T) (fixture, string, search) {
			ms := &musicServer{answer: func(url.Values) []string { return []string{album} }}
			f := seedArtist(t, ms.start(t))
			return f.fixture, album, func(t *testing.T, sr *Searcher) domain.Job { return f.albumJob(t, sr, lta, nil) }
		},
	} {
		for _, c := range []struct {
			name                string
			dangerous, unread   bool
			wantPicked, wantEnd bool
		}{{"never downloaded", false, false, true, true}, {"dangerous", true, false, false, true}, {"dangerous, unreadable", true, true, false, false}} {
			check := func(t *testing.T, feed bool) {
				f, release, run := seeded(t)
				if feed {
					feedOn(t, f)
					run = func(t *testing.T, sr *Searcher) domain.Job { return runKind(t, f, sr, jobs.KindFeedCheck, nil, nil) }
				}
				if c.dangerous {
					// Its turned-down mark is gone; only the failed Download still tells.
					id := addRelease(t, f, release, "refused")
					exec(t, f, "UPDATE releases SET matched_slot_ids = '[]' WHERE id = ?", id)
					failedDownload(t, f, id, "0123456789abcdef0123456789abcdef01234567", "dangerous files: setup.exe")
				}
				if c.unread {
					exec(t, f, "ALTER TABLE downloads RENAME COLUMN external_id TO external_id_gone")
				}
				j := run(t, &Searcher{Store: f.s})
				var picked int
				if err := f.s.Read().QueryRow("SELECT count(*) FROM releases WHERE state = 'chosen'").Scan(&picked); err != nil {
					t.Fatal(err)
				}
				t.Logf("job %s, error %+v, picked %d", j.State, j.Error, picked)
				if (picked > 0) != c.wantPicked || (j.State == "done") != c.wantEnd {
					t.Errorf("job %s, picked %d", j.State, picked)
				}
				var searching int
				if err := f.s.Read().QueryRow("SELECT count(*) FROM slots WHERE state = 'searching'").Scan(&searching); err != nil || searching != 0 {
					t.Errorf("%d Slots left searching, %v", searching, err)
				}
			}
			t.Run(name+" "+c.name, func(t *testing.T) { check(t, false) })
			t.Run(name+" feed "+c.name, func(t *testing.T) { check(t, true) })
		}
	}
}

// A Release whose wait is over stays held while it cannot be read whether its
// files were a program, and is refused once it can. A person's pick fails too.
func TestHeldAndPickedWaitWhenDangerousCannotBeRead(t *testing.T) {
	const h = "0123456789abcdef0123456789abcdef01234567"
	f := seed(t, "http://127.0.0.1:1/api")
	held := addRelease(t, f, web1080, "held")
	exec(t, f, `UPDATE releases SET info_hash = ?, verdict = json('{"outcome":"held","reasons":[]}') WHERE id = ?`, h, held)
	exec(t, f, `UPDATE slots SET state = 'held', held_release_id = ?, next_try_at = ? WHERE id = ?`, held, database.FormatTime(time.Now().Add(-time.Minute)), f.slotID)
	other := addRelease(t, f, "Dune.Part.Two.2024.1080p.WEB-DL-OTHERNAME", "turned_down")
	failedDownload(t, f, other, h, "dangerous files: Dune.mkv.exe")
	chosen := 0
	sr := &Searcher{Store: f.s, OnChosen: func(context.Context, int64, int64) { chosen++ }}
	exec(t, f, "ALTER TABLE downloads RENAME COLUMN external_id TO external_id_gone")
	runKind(t, f, sr, jobs.KindGrabHeld, nil, nil)
	if r, sl := relByName(t, f, web1080), slotState(t, f); chosen != 0 || r.State != "held" || sl.State != mediafiles.SlotHeld {
		t.Fatalf("unreadable: sent %d, Release %s, Slot %s", chosen, r.State, sl.State)
	}
	for _, force := range []bool{false, true} {
		var nf *NeedsForceError
		if _, err := sr.Choose(context.Background(), held, f.slotID, force, domain.System); err == nil || errors.As(err, &nf) || chosen != 0 {
			t.Fatalf("picked by hand while unreadable, force %v: %v, sent %d", force, err, chosen)
		}
	}
	exec(t, f, "ALTER TABLE downloads RENAME COLUMN external_id_gone TO external_id")
	runKind(t, f, sr, jobs.KindGrabHeld, nil, nil)
	if r, sl := relByName(t, f, web1080), slotState(t, f); chosen != 0 || r.State != "refused" || sl.State != mediafiles.SlotWanted {
		t.Fatalf("readable again: sent %d, Release %s, Slot %s", chosen, r.State, sl.State)
	}
}

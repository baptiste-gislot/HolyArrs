package sources

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// A list of turned-down Releases that cannot be read once is asked for again;
// a second failure is kept for the search.
func TestTurnedDownListsAskAgain(t *testing.T) {
	busy := errors.New("database is locked")
	for _, c := range []struct {
		name  string
		fails int
		err   error
	}{{"read at once", 0, nil}, {"failed once", 1, nil}, {"failed twice", 2, busy}} {
		t.Run(c.name, func(t *testing.T) {
			reads := 0
			l := &turnedDownLists{slotIDs: []int64{1, 2}, read: func(ids []int64) (map[int64][]string, error) {
				if reads++; reads <= c.fails {
					return nil, busy
				}
				return map[int64][]string{1: {"First.1080p-GRP"}, 2: {"Second.1080p-GRP"}}, nil
			}}
			got := (mediafiles.ReleaseFacts{Name: "First.1080p-GRP"}).TurnedDownIn(l.of(1))
			if got != (c.err == nil) || !errors.Is(l.err, c.err) {
				t.Fatalf("turned down %v, error %v", got, l.err)
			}
			before := reads
			l.of(2)
			if !errors.Is(l.err, c.err) || c.err != nil && reads != before {
				t.Fatalf("after a second failure: error %v, %d more reads", l.err, reads-before)
			}
		})
	}
}

// Shows, season packs and albums do as movies do: a search or feed check that
// cannot read what was turned down fails and picks nothing.
func TestSearchStopsWhenTurnedDownCannotBeRead(t *testing.T) {
	const pack, album = "Copper.Valley.S01.1080p.WEB-DL.H.264-QUILL", "Velvet Cartography - Low Tide Atlas (2019) [FLAC]"
	const episode = "Copper.Valley.S01E02.1080p.WEB-DL.H.264-QUILL"
	ctx := context.Background()
	show := func(name string, feed bool) func(*testing.T) (fixture, int64, func(*testing.T, *Searcher) domain.Job) {
		return func(t *testing.T) (fixture, int64, func(*testing.T, *Searcher) domain.Job) {
			ts := &tvServer{answer: func(url.Values) []string { return []string{name} }}
			f := seedShow(t, ts.start(t), nil)
			return f.fixture, f.slots["S01E02"], func(t *testing.T, sr *Searcher) domain.Job {
				if feed {
					return runKind(t, f.fixture, sr, jobs.KindFeedCheck, nil, nil)
				}
				if name == pack {
					return runKind(t, f.fixture, sr, jobs.KindSearchSeason, &domain.Subject{Type: "part", ID: f.parts[1]}, map[string]any{"version_id": f.verID})
				}
				return runKind(t, f.fixture, sr, jobs.KindSearchSlot, &domain.Subject{Type: "slot", ID: f.slots["S01E02"]}, nil)
			}
		}
	}
	for name, seeded := range map[string]func(*testing.T) (fixture, int64, func(*testing.T, *Searcher) domain.Job){
		"episode":      show(episode, false),
		"season":       show(pack, false),
		"episode feed": show(episode, true),
		"season feed":  show(pack, true),
		"album feed": func(t *testing.T) (fixture, int64, func(*testing.T, *Searcher) domain.Job) {
			ms := &musicServer{answer: func(url.Values) []string { return []string{album} }}
			f := seedArtist(t, ms.start(t))
			return f.fixture, f.slots[ltaTracks[0]], func(t *testing.T, sr *Searcher) domain.Job {
				return runKind(t, f.fixture, sr, jobs.KindFeedCheck, nil, nil)
			}
		},
		"album": func(t *testing.T) (fixture, int64, func(*testing.T, *Searcher) domain.Job) {
			ms := &musicServer{answer: func(url.Values) []string { return []string{album} }}
			f := seedArtist(t, ms.start(t))
			return f.fixture, f.slots[ltaTracks[0]], func(t *testing.T, sr *Searcher) domain.Job { return f.albumJob(t, sr, lta, nil) }
		},
	} {
		for _, broken := range []bool{false, true} {
			t.Run(name+map[bool]string{false: " read", true: " unreadable"}[broken], func(t *testing.T) {
				f, slot, search := seeded(t)
				if broken {
					// A row SQLite cannot take apart fails every read of the list.
					id := addRelease(t, f, "Some.Other.Release-GRP", "turned_down")
					exec(t, f, "UPDATE releases SET matched_slot_ids = 'x' WHERE id = ?", id)
				}
				j := search(t, &Searcher{Store: f.s})
				var picked int
				if err := f.s.Read().QueryRowContext(ctx, "SELECT count(*) FROM releases WHERE state = 'chosen'").Scan(&picked); err != nil {
					t.Fatal(err)
				}
				var state string
				if err := f.s.Read().QueryRowContext(ctx, "SELECT state FROM slots WHERE id = ?", slot).Scan(&state); err != nil {
					t.Fatal(err)
				}
				t.Logf("job %s, error %+v, picked %d, slot %s", j.State, j.Error, picked, state)
				if failed := j.State != "done"; failed != broken || (picked == 0) != broken {
					t.Errorf("job %s, picked %d", j.State, picked)
				}
				if broken && state == string(mediafiles.SlotSearching) {
					t.Error("the Slot is left searching")
				}
			})
		}
	}
}

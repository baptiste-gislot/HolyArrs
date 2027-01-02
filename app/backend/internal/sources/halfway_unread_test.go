package sources

import (
	"bytes"
	"context"
	"log"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// halfwayCases gives a feed check with two copies of a movie, show or album,
// and the two ways its lists stop being readable.
func halfwayCases() (map[string]func(*testing.T) fixture, map[string]func(*testing.T, fixture)) {
	const episode, album = "Copper.Valley.S01E02.1080p.WEB-DL.H.264-QUILL", "Velvet Cartography - Low Tide Atlas (2019) [FLAC]"
	seeds := map[string]func(*testing.T) fixture{
		"movie": func(t *testing.T) fixture {
			lf := &liveFeed{}
			lf.set(feedOf(item(web1080, time.Now().Add(-2*time.Hour), 50, "")))
			f := seed(t, lf.url(t))
			secondCopy(t, f)
			return f
		},
		"show": func(t *testing.T) fixture {
			ts := &tvServer{answer: func(url.Values) []string { return []string{episode} }}
			f := seedShow(t, ts.start(t), nil)
			copySlots(t, f.fixture, f.slots["S01E02"])
			return f.fixture
		},
		"album": func(t *testing.T) fixture {
			ms := &musicServer{answer: func(url.Values) []string { return []string{album} }}
			f := seedArtist(t, ms.start(t))
			f.addCopy(t)
			return f.fixture
		},
	}
	breaks := map[string]func(*testing.T, fixture){
		"dangerous": func(t *testing.T, f fixture) {
			exec(t, f, "ALTER TABLE downloads RENAME COLUMN external_id TO external_id_gone")
		},
		"turned down": func(t *testing.T, f fixture) {
			id := addRelease(t, f, "Some.Other.Release-GRP", "turned_down")
			exec(t, f, "UPDATE releases SET matched_slot_ids = 'x' WHERE id = ?", id)
		},
	}
	return seeds, breaks
}

// A list that stops being readable halfway through a feed check does not cost a
// title's second copy the Release the first one took (#3601, #3609).
func TestFeedCheckKeepsGoingWhenAListFailsHalfway(t *testing.T) {
	seeds, breaks := halfwayCases()
	for name, seeded := range seeds {
		for list, breakIt := range breaks {
			t.Run(name+" "+list, func(t *testing.T) {
				f := seeded(t)
				feedOn(t, f)
				sent, broken := 0, false
				sr := &Searcher{Store: f.s, OnChosen: func(context.Context, int64, int64) { sent++ }}
				beforeSettle = func(int64) {
					if !broken {
						broken = true
						breakIt(t, f)
					}
				}
				t.Cleanup(func() { beforeSettle = nil })
				j := runKind(t, f, sr, jobs.KindFeedCheck, nil, nil)
				if j.State != "done" || sent != 2 {
					t.Fatalf("job %s %v, %d copies sent", j.State, j.Error, sent)
				}
			})
		}
	}
}

// A Release one copy may not have stays refused when the feed check goes on with
// the lists it read at the start: turned down for the second copy, or dangerous
// for both (#3601, #3609).
func TestFeedCheckStillRefusesWhenAListFailsHalfway(t *testing.T) {
	releases := map[string]string{
		"movie": web1080,
		"show":  "Copper.Valley.S01E02.1080p.WEB-DL.H.264-QUILL",
		"album": "Velvet Cartography - Low Tide Atlas (2019) [FLAC]",
	}
	const second = "version_id = (SELECT max(id) FROM versions)"
	seeds, breaks := halfwayCases()
	for name, seeded := range seeds {
		for list, breakIt := range breaks {
			t.Run(name+" "+list, func(t *testing.T) {
				f := seeded(t)
				feedOn(t, f)
				want := 0 // dangerous files are refused for every copy
				if list == "turned down" {
					want = 1
					id := addRelease(t, f, releases[name], "turned_down")
					exec(t, f, "UPDATE releases SET matched_slot_ids = (SELECT json_group_array(id) FROM slots WHERE "+second+") WHERE id = ?", id)
				} else {
					id := addRelease(t, f, releases[name], "refused")
					exec(t, f, "UPDATE releases SET matched_slot_ids = '[]' WHERE id = ?", id)
					failedDownload(t, f, id, "0123456789abcdef0123456789abcdef01234567", "dangerous files: setup.exe")
				}
				sent, broken := 0, false
				sr := &Searcher{Store: f.s, OnChosen: func(context.Context, int64, int64) { sent++ }}
				beforeSettle = func(int64) {
					if !broken {
						broken = true
						breakIt(t, f)
					}
				}
				t.Cleanup(func() { beforeSettle = nil })
				j := runKind(t, f, sr, jobs.KindFeedCheck, nil, nil)
				var taken int
				if err := f.s.Read().QueryRow("SELECT count(*) FROM slots WHERE " + second + " AND state IN ('chosen', 'held', 'downloading')").Scan(&taken); err != nil {
					t.Fatal(err)
				}
				if j.State != "done" || !broken || sent != want || taken != 0 {
					t.Fatalf("job %s %v, broken %v, %d sent, %d Slots of the second copy took it", j.State, j.Error, broken, sent, taken)
				}
			})
		}
	}
}

// A discography is not shared with another album while a list can't be read,
// and one line says so (#3601, #3609).
func TestShareDiscographyUnreadSharesNothing(t *testing.T) {
	var feed []string
	f, sr := waitingDiscography(t, &feed)
	id := relByName(t, f.fixture, discogName).ID
	exec(t, f.fixture, "ALTER TABLE downloads RENAME COLUMN external_id TO external_id_gone")
	var out bytes.Buffer
	old := log.Writer()
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(old) })
	sent := 0
	sr.OnChosen = func(context.Context, int64, int64) { sent++ }
	sr.shareDiscography(t.Context(), domain.System, nil, f.slots[hsTracks[0]], id)
	f.wantTracks(t, "after the share", append(hsTracks[:2:2], ltaTracks...), mediafiles.SlotHeld)
	if n := strings.Count(out.String(), "not shared with other albums"); n != 1 || sent != 0 {
		t.Fatalf("%d lines, %d sent: %s", n, sent, out.String())
	}
}

// A waiting season pack writes one line a run, not one per episode, and a pick
// of it by hand fails while the list can't be read (#3609).
func TestHeldPackUnreadLogsOnceAndRefusesByHand(t *testing.T) {
	const pack = "Copper.Valley.S01.1080p.WEB-DL.H.264-QUILL"
	f := seedShow(t, "http://127.0.0.1:1/api", nil)
	held := addRelease(t, f.fixture, pack, "held")
	ids := []int64{f.slots["S01E01"], f.slots["S01E02"], f.slots["S01E03"]}
	exec(t, f.fixture, `UPDATE releases SET verdict = json('{"outcome":"held","reasons":[]}'), matched_slot_ids = ? WHERE id = ?`, jsonText(ids), held)
	for _, id := range ids {
		exec(t, f.fixture, `UPDATE slots SET state = 'held', held_release_id = ?, next_try_at = ? WHERE id = ?`, held, database.FormatTime(time.Now().Add(-time.Minute)), id)
	}
	exec(t, f.fixture, "ALTER TABLE downloads RENAME COLUMN external_id TO external_id_gone")
	var out bytes.Buffer
	old := log.Writer()
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(old) })
	sent := 0
	sr := &Searcher{Store: f.s, OnChosen: func(context.Context, int64, int64) { sent++ }}
	runKind(t, f.fixture, sr, jobs.KindGrabHeld, nil, nil)
	if n := strings.Count(out.String(), "keeps waiting"); n != 1 || sent != 0 {
		t.Fatalf("%d lines, %d sent: %s", n, sent, out.String())
	}
	for _, force := range []bool{false, true} {
		if _, err := sr.Choose(t.Context(), held, 0, force, domain.System); err == nil || !strings.Contains(err.Error(), "external_id") || sent != 0 {
			t.Fatalf("picked by hand, force %v: %v, sent %d", force, err, sent)
		}
	}
}

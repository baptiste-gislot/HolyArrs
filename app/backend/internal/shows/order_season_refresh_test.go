package shows

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/library"
	"github.com/HolyArrs/holyarrs/app/backend/internal/metadata"
)

const longOrder = "64a0f1c2b7d8e9001c2a3b4d"

// longGroups is one episode order: per order season, its TMDB episode ids.
// during, when set, runs once while an order is being read.
type longGroups struct {
	seasons map[int][]string
	during  func()
}

func (g *longGroups) EpisodeGroups(context.Context, string) ([]metadata.EpisodeGroupInfo, error) {
	return []metadata.EpisodeGroupInfo{{ID: longOrder, Name: "TVDB order"}}, nil
}

func (g *longGroups) EpisodeGroup(context.Context, string) (metadata.EpisodeGroup, error) {
	if f := g.during; f != nil {
		g.during = nil
		f()
	}
	out := metadata.EpisodeGroup{ID: longOrder}
	for n := 1; n <= 9; n++ {
		gs := metadata.GroupSeason{Name: "Season " + strconv.Itoa(n), Order: n}
		for i, id := range g.seasons[n] {
			gs.Episodes = append(gs.Episodes, metadata.GroupEpisode{ID: id, Order: i})
		}
		out.Seasons = append(out.Seasons, gs)
	}
	return out, nil
}

// longShow is a show with the given TMDB episodes, one a week.
func longShow(eps ...[2]int) metadata.Show {
	sh := metadata.Show{Source: "tmdb", Name: "Long Show", Year: 2004, Status: "running", IDs: map[string]string{"tmdb": "30984"}}
	seen := map[int]bool{}
	for i, ep := range eps {
		if !seen[ep[0]] {
			seen[ep[0]] = true
			sh.Seasons = append(sh.Seasons, metadata.Season{Number: ep[0], Name: "Season " + strconv.Itoa(ep[0])})
		}
		day := time.Date(2004, 10, 5+7*i, 0, 0, 0, 0, time.UTC)
		sh.Episodes = append(sh.Episodes, metadata.Episode{Season: ep[0], Number: ep[1], Name: "Episode", ID: epID(ep[0], ep[1]), AirDate: &day, AirDay: day.Format("2006-01-02")})
	}
	return sh
}

func epID(season, episode int) string { return strconv.Itoa(season*1000 + episode) }

type longRig struct {
	svc    *Service
	s      *database.Store
	src    *fakeShows
	groups *longGroups
	id     int64
}

// seedLong adds a show that follows an episode order.
func seedLong(t *testing.T, choice string, order map[int][]string, eps ...[2]int) longRig {
	t.Helper()
	r := longRig{s: open(t), src: &fakeShows{}, groups: &longGroups{seasons: order}}
	sh := longShow(eps...)
	r.src.set(sh, "tmdb:30984")
	r.id = seedShow(t, r.s, sh, choice).ID
	r.svc = showService(r.s, metadata.ShowSources{"tmdb": r.src})
	r.svc.EpisodeGroups = r.groups
	g := longOrder
	if _, err := r.svc.Edit(context.Background(), r.id, library.TitleChange{EpisodeGroupID: &g}, false, domain.System); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Regroup(context.Background(), r.id, nil, domain.System); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r longRig) tick(t *testing.T, season int, keep bool) {
	t.Helper()
	if err := r.svc.TickSeason(context.Background(), r.id, season, keep, domain.System); err != nil {
		t.Fatal(err)
	}
}

// refresh lists eps as the show's episodes, in order, and refreshes it.
func (r longRig) refresh(t *testing.T, order map[int][]string, eps ...[2]int) map[string]epRow {
	t.Helper()
	r.groups.seasons = order
	r.src.set(longShow(eps...), "tmdb:30984")
	if _, err := r.svc.RefreshShow(context.Background(), r.id, domain.System, nil); err != nil {
		t.Fatal(err)
	}
	return episodes(t, r.s, r.id)
}

// A new episode takes the switch of its own order season, not that of the
// stored season it shares with another one.
func TestNewEpisodeFollowsItsOrderSeason(t *testing.T) {
	r := seedLong(t, library.SeasonsAll, map[int][]string{1: {"1001", "1002"}, 2: {"1003"}}, [2]int{1, 1}, [2]int{1, 2}, [2]int{1, 3})
	r.tick(t, 2, false)
	eps := r.refresh(t, map[int][]string{1: {"1001", "1002"}, 2: {"1003", "1004"}, 3: {"1005"}},
		[2]int{1, 1}, [2]int{1, 2}, [2]int{1, 3}, [2]int{1, 4}, [2]int{1, 5})
	if eps["S01E04"].Keep || !eps["S01E01"].Keep {
		t.Fatalf("a new episode of an order season that is off: %+v", eps)
	}
	if orderSeason(t, r.s, r.id, 2).KeepUpToDate {
		t.Fatal("the new episode turned order season 2 back on")
	}
	if !eps["S01E05"].Keep {
		t.Fatal("the first episode of an order season does not follow the stored season")
	}
}

// The reverse: an order season that is on goes on into a stored season that
// is off, and old ticks left there do not wake with it.
func TestNewEpisodeWakesItsStoredSeason(t *testing.T) {
	r := seedLong(t, library.SeasonsAll, map[int][]string{1: {"1001"}, 2: {"1002"}, 3: {"2001"}}, [2]int{1, 1}, [2]int{1, 2}, [2]int{2, 1})
	r.tick(t, 3, false)
	execT(t, r.s, "UPDATE items SET keep_up_to_date = 1 WHERE title_id = ? AND json_extract(numbers, '$.season') = 2", r.id)
	eps := r.refresh(t, map[int][]string{1: {"1001"}, 2: {"1002", "2002"}, 3: {"2001"}}, [2]int{1, 1}, [2]int{1, 2}, [2]int{2, 1}, [2]int{2, 2})
	if !eps["S02E02"].Keep || !partKeep(t, r.s, r.id, 2) {
		t.Fatalf("a new episode of an order season that is on: kept %v, stored season %v", eps["S02E02"].Keep, partKeep(t, r.s, r.id, 2))
	}
	if eps["S02E01"].Keep {
		t.Fatal("an old tick of another order season woke up")
	}
}

// Future episodes only: the aired ones are off by that choice, so they do not
// keep a new episode of their order season off.
func TestNewEpisodeOfAFutureOnlyShow(t *testing.T) {
	r := seedLong(t, library.SeasonsAll, map[int][]string{1: {"1001"}}, [2]int{1, 1})
	execT(t, r.s, "UPDATE titles SET future_from = ? WHERE id = ?", database.FormatTime(time.Date(2004, 10, 8, 0, 0, 0, 0, time.UTC)), r.id)
	execT(t, r.s, "UPDATE items SET keep_up_to_date = 0 WHERE title_id = ?", r.id)
	if eps := r.refresh(t, map[int][]string{1: {"1001", "1002"}}, [2]int{1, 1}, [2]int{1, 2}); !eps["S01E02"].Keep || eps["S01E01"].Keep {
		t.Fatalf("future only: %+v", eps)
	}
}

// An order season over two stored seasons, specials, and an episode the order
// leaves out.
func TestTickOrderSeasonAcrossStoredSeasons(t *testing.T) {
	r := seedLong(t, library.SeasonsAll, map[int][]string{1: {"1001"}, 2: {"1002", "2001"}},
		[2]int{0, 1}, [2]int{1, 1}, [2]int{1, 2}, [2]int{2, 1}, [2]int{2, 2})
	execT(t, r.s, "UPDATE parts SET keep_up_to_date = 1 WHERE title_id = ?", r.id)
	execT(t, r.s, "UPDATE items SET keep_up_to_date = 1 WHERE title_id = ?", r.id)
	kept := func() map[string]bool {
		out := map[string]bool{}
		for k, e := range episodes(t, r.s, r.id) {
			out[k] = e.Keep
		}
		return out
	}
	r.tick(t, 2, false)
	if k := kept(); k["S01E02"] || k["S02E01"] || !k["S01E01"] || !k["S00E01"] || !k["S02E02"] {
		t.Fatalf("order season 2 off: %v", k)
	}
	if !partKeep(t, r.s, r.id, 1) || !partKeep(t, r.s, r.id, 2) {
		t.Fatal("a stored season with a kept episode went off")
	}
	r.tick(t, 0, false)
	if k := kept(); k["S00E01"] || !k["S01E01"] || partKeep(t, r.s, r.id, 0) {
		t.Fatalf("specials off: %v", k)
	}
	r.tick(t, 1, false)
	if k := kept(); k["S01E01"] || !k["S02E02"] {
		t.Fatalf("the episode outside the order follows no season switch: %v", k)
	}
	r.tick(t, 2, true)
	if k := kept(); !k["S01E02"] || !k["S02E01"] || k["S01E01"] || k["S00E01"] || !partKeep(t, r.s, r.id, 1) {
		t.Fatalf("order season 2 on: %v", k)
	}
}

// The switch shows on only when a search would take the season: an episode is
// kept and its stored season is on.
func TestOrderSeasonSwitchNeedsTheStoredSeason(t *testing.T) {
	_, s, ti := seedBleachLike(t)
	execT(t, s, "UPDATE parts SET keep_up_to_date = 0 WHERE title_id = ? AND number = 1", ti.ID)
	if orderSeason(t, s, ti.ID, 1).KeepUpToDate || !orderSeason(t, s, ti.ID, 3).KeepUpToDate {
		t.Fatal("a season that is not searched shows as on")
	}
}

// Deleting an order season leaves a stored season that is on and still empty.
func TestDeleteOrderSeasonLeavesEmptySeasonOn(t *testing.T) {
	svc, s, ti := seedBleachLike(t)
	execT(t, s, `INSERT INTO parts (title_id, kind, number, name, keep_up_to_date, source_ids, pressings, created_at, created_by, updated_at, updated_by)
		VALUES (?, 'season', 4, 'Season 4', 1, '{}', '[]', 'a', '{}', 'a', '{}')`, ti.ID)
	three := 3
	if _, err := svc.RemoveEpisodes(context.Background(), ti.ID, library.RemoveScope{Season: &three}, library.RemoveChoice{}, true, domain.System); err != nil {
		t.Fatal(err)
	}
	if partKeep(t, s, ti.ID, 2) {
		t.Fatal("the stored season of the deleted episodes stayed on")
	}
	if !partKeep(t, s, ti.ID, 4) || !partKeep(t, s, ti.ID, 1) {
		t.Fatal("deleting one order season turned another stored season off")
	}
}

// Season history takes the page's season number through the order.
func TestHistoryOfAnOrderSeason(t *testing.T) {
	_, s, ti := seedBleachLike(t)
	eps := episodes(t, s, ti.ID)
	for k, e := range eps {
		slot := e.SlotID
		if err := s.AddEvent(context.Background(), &domain.Event{Actor: domain.System, Kind: domain.EventGateOpened, TitleID: &ti.ID, SlotID: &slot, Summary: k}); err != nil {
			t.Fatal(err)
		}
	}
	for season, want := range map[int][]string{2: {"S01E03", "S01E04"}, 3: {"S02E01", "S02E02"}, 9: nil} {
		rec := httptest.NewRecorder()
		listEvents(s, nil, rec, httptest.NewRequest("GET", "/api/v1/events?title="+strconv.FormatInt(ti.ID, 10)+"&season="+strconv.Itoa(season), nil))
		var body struct {
			Events []struct {
				Summary string `json:"summary"`
			} `json:"events"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, e := range body.Events {
			got[e.Summary] = true
		}
		if len(got) != len(want) {
			t.Fatalf("season %d: %v, want %v", season, got, want)
		}
		for _, w := range want {
			if !got[w] {
				t.Fatalf("season %d: %v, want %v", season, got, want)
			}
		}
	}
}

func TestDeleteMissingOrderSeason(t *testing.T) {
	svc, _, ti := seedBleachLike(t)
	zero := 0
	if _, err := svc.RemoveEpisodes(context.Background(), ti.ID, library.RemoveScope{Season: &zero}, library.RemoveChoice{}, false, domain.System); !errors.Is(err, library.ErrNoSuchSeason) {
		t.Fatalf("specials of a show with none: %v", err)
	}
}

package sources

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// orderShow follows an order where TMDB S01E01 is season 1 and S01E02 and
// S01E03 are season 2, so TMDB season 2 is season 3.
func orderShow(t *testing.T, ts *tvServer, set func(string, *mediafiles.Slot)) showFix {
	t.Helper()
	f := seedShow(t, ts.start(t), set)
	exec(t, f.fixture, "UPDATE titles SET episode_group_id = 'g1' WHERE id = ?", f.titleID)
	for l, n := range map[string][2]int{"S01E01": {1, 1}, "S01E02": {2, 1}, "S01E03": {2, 2}, "S02E01": {3, 1}, "S02E02": {3, 2}} {
		setAlt(t, f, l, n[0], n[1])
	}
	return f
}

func (f showFix) searchOrder(t *testing.T, params map[string]any, part int, labels ...string) domain.Job {
	t.Helper()
	p := map[string]any{"version_id": f.verID, "by_hand": true}
	ids := []int64{}
	for _, l := range labels {
		ids = append(ids, f.slots[l])
	}
	p["slot_ids"] = ids
	for k, v := range params {
		p[k] = v
	}
	j := runKind(t, f.fixture, &Searcher{Store: f.s}, jobs.KindSearchSeason, &domain.Subject{Type: "part", ID: f.parts[part]}, p)
	if j.State != "done" {
		t.Fatalf("job %s %+v", j.State, j.Error)
	}
	return j
}

// A search kept to one order season asks for its number, takes its pack and
// leaves the stored season's other episodes alone.
func TestHandleSeason_OrderSeasonTakesItsPack(t *testing.T) {
	const name = "Copper.Valley.S02.1080p.WEB-DL.H.264-QUILL"
	ts := &tvServer{answer: func(q url.Values) []string {
		if q.Get("season") == "2" {
			return []string{name}
		}
		return nil
	}}
	f := orderShow(t, ts, nil)
	j := f.searchOrder(t, nil, 1, "S01E02", "S01E03")
	for _, q := range ts.queries {
		if q.Get("t") == "tvsearch" && q.Get("season") != "2" {
			t.Fatalf("asked for another season: %v", q)
		}
	}
	if pack := relByName(t, f.fixture, name); pack.State != "chosen" || !slices.Equal(PickSlots(pack), []int64{f.slots["S01E02"], f.slots["S01E03"]}) {
		t.Fatalf("pack %s %v %v; %+v", pack.State, PickSlots(pack), reasonCodes(pack), j.Result)
	}
	for l, want := range map[string]mediafiles.SlotState{"S01E01": mediafiles.SlotWanted, "S01E02": mediafiles.SlotChosen, "S02E01": mediafiles.SlotWanted} {
		if st := f.state(t, l); st != want {
			t.Errorf("%s is %s, want %s", l, st, want)
		}
	}
}

// It keeps to the states a season search takes: episodes not out yet or
// waiting for a decision are left alone.
func TestHandleSeason_OrderSeasonKeepsTheStates(t *testing.T) {
	ts := &tvServer{answer: func(url.Values) []string { return nil }}
	f := orderShow(t, ts, func(l string, sl *mediafiles.Slot) {
		if l == "S01E03" {
			sl.State = mediafiles.SlotNeedsADecision
		}
	})
	f.searchOrder(t, nil, 1, "S01E02", "S01E03")
	if got := queuedSlots(t, f); !slices.Equal(got, []int64{f.slots["S01E02"]}) {
		t.Fatalf("order season 2 searched %v", got)
	}
	exec(t, f.fixture, "DELETE FROM jobs")
	f.searchOrder(t, nil, 2, "S02E01", "S02E02")
	if got := queuedSlots(t, f); !slices.Equal(got, []int64{f.slots["S02E01"]}) {
		t.Fatalf("order season 3 searched %v", got)
	}
}

type orderCatalog struct {
	Catalog
	title mediafiles.Title
}

func (c orderCatalog) TitleFromPath(http.ResponseWriter, *http.Request) (mediafiles.Title, bool) {
	return c.title, true
}
func (orderCatalog) EpisodeLabels(context.Context, []int64) string { return "" }
func (orderCatalog) AlbumLabels(context.Context, []int64) string   { return "" }

// "Choose a release" for a season lists what the search of that order season
// found, not the releases of another one in the same stored season.
func TestTitleReleasesByOrderSeason(t *testing.T) {
	ts := &tvServer{answer: func(q url.Values) []string {
		if s := q.Get("season"); s != "" {
			return []string{"Copper.Valley.S0" + s + ".1080p.WEB-DL.H.264-QUILL"}
		}
		return nil
	}}
	f := orderShow(t, ts, nil)
	list := map[string]any{"choose": false}
	f.searchOrder(t, list, 2, "S02E01", "S02E02")
	f.searchOrder(t, list, 1, "S01E02", "S01E03")
	f.searchOrder(t, list, 1, "S01E01")
	names := func(season int) []string {
		t.Helper()
		h := &Handlers{Store: f.s, Catalog: orderCatalog{title: mustTitle(t, f)}}
		rec := httptest.NewRecorder()
		h.titleReleases(rec, httptest.NewRequest("GET", "/?season="+strconv.Itoa(season), nil))
		var body struct {
			Releases []struct {
				Name string `json:"name"`
			} `json:"releases"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %s %v", rec.Code, rec.Body, err)
		}
		out := []string{}
		for _, r := range body.Releases {
			out = append(out, r.Name)
		}
		return out
	}
	for n := 1; n <= 3; n++ {
		if got, want := names(n), []string{"Copper.Valley.S0" + strconv.Itoa(n) + ".1080p.WEB-DL.H.264-QUILL"}; !slices.Equal(got, want) {
			t.Errorf("order season %d lists %v, want %v", n, got, want)
		}
	}
	if got := names(9); len(got) != 0 {
		t.Errorf("a season the order does not have lists %v", got)
	}
	// The clean-up keeps each season's newest search too.
	keep, err := newestSearchJobs(context.Background(), f.s.Read())
	if err != nil || len(keep) != 3 {
		t.Fatalf("kept searches %v %v", keep, err)
	}
}

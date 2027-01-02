package shows

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
	"github.com/HolyArrs/holyarrs/app/backend/internal/sources"
)

func orderSearch(t *testing.T, h *SearchHandlers, s *database.Store, id int64, in sources.TitleSearchIn, code int) []domain.Job {
	t.Helper()
	ctx := context.Background()
	execT(t, s, "DELETE FROM jobs")
	var ti mediafiles.Title
	if err := mediafiles.LoadTitle(ctx, s.Read(), id, &ti); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.Search(rec, httptest.NewRequest(http.MethodPost, "/", nil), ti, in)
	if rec.Code != code {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	js, err := database.Select[domain.Job](ctx, s.Read(), "jobs", "1 = 1 ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	return js
}

func jobSlots(j domain.Job) []int64 {
	var out []int64
	ids, _ := j.Params["slot_ids"].([]any)
	for _, v := range ids {
		out = append(out, int64(v.(float64)))
	}
	slices.Sort(out)
	return out
}

// Searching an order season stays one season search, kept to its episodes.
func TestSearchOrderSeasonIsOneSeasonSearch(t *testing.T) {
	_, s, ti := seedBleachLike(t)
	h := &SearchHandlers{Store: s, Queue: jobs.New(s, jobs.Options{})}
	eps := episodes(t, s, ti.ID)
	no := false
	for season, want := range map[int][]string{1: {"S01E01", "S01E02"}, 2: {"S01E03", "S01E04"}, 3: {"S02E01", "S02E02"}} {
		slots := []int64{eps[want[0]].SlotID, eps[want[1]].SlotID}
		for _, choose := range []*bool{nil, &no} {
			js := orderSearch(t, h, s, ti.ID, sources.TitleSearchIn{Season: &season, Choose: choose}, http.StatusAccepted)
			if len(js) != 1 || js[0].Kind != jobs.KindSearchSeason || !slices.Equal(jobSlots(js[0]), slots) {
				t.Fatalf("order season %d: %+v, want one season search of %v", season, js, slots)
			}
		}
	}
	nine := 9
	orderSearch(t, h, s, ti.ID, sources.TitleSearchIn{Season: &nine}, http.StatusNotFound)
	// Two order seasons of one stored season do not count as the same search.
	one, two := 1, 2
	orderSearch(t, h, s, ti.ID, sources.TitleSearchIn{Season: &one}, http.StatusAccepted)
	rec := httptest.NewRecorder()
	var again mediafiles.Title
	_ = mediafiles.LoadTitle(context.Background(), s.Read(), ti.ID, &again)
	h.Search(rec, httptest.NewRequest(http.MethodPost, "/", nil), again, sources.TitleSearchIn{Season: &two})
	var n int
	_ = s.Read().QueryRow("SELECT count(*) FROM jobs WHERE kind = 'search_season'").Scan(&n)
	if n != 2 {
		t.Fatalf("%d season searches for two order seasons", n)
	}
}

// An order season over two stored seasons is one search of each.
func TestSearchOrderSeasonAcrossStoredSeasons(t *testing.T) {
	_, s, ti := seedBleachLike(t)
	execT(t, s, "UPDATE items SET numbers = json_set(numbers, '$.alt_season', 2, '$.alt_episode', 3) WHERE title_id = ? AND json_extract(numbers, '$.season') = 2 AND json_extract(numbers, '$.episode') = 1", ti.ID)
	h := &SearchHandlers{Store: s, Queue: jobs.New(s, jobs.Options{})}
	eps := episodes(t, s, ti.ID)
	two := 2
	js := orderSearch(t, h, s, ti.ID, sources.TitleSearchIn{Season: &two}, http.StatusAccepted)
	if len(js) != 2 || !slices.Equal(jobSlots(js[0]), []int64{eps["S01E03"].SlotID, eps["S01E04"].SlotID}) || !slices.Equal(jobSlots(js[1]), []int64{eps["S02E01"].SlotID}) {
		t.Fatalf("jobs %+v", js)
	}
}

// The imports tried again first are those of the order season's episodes.
func TestSearchOrderSeasonRetriesItsOwnImports(t *testing.T) {
	_, s, ti := seedBleachLike(t)
	execT(t, s, "INSERT INTO downloaders (id, created_at, created_by, updated_at, updated_by, name, adapter, protocol, url) VALUES (7, 'a', '{}', 'a', '{}', 'qb', 'qbittorrent', 'torrent', 'http://x')")
	execT(t, s, "INSERT INTO downloads (id, created_at, created_by, updated_at, updated_by, downloader_id, external_id, progress, state, started_by) VALUES (900, 'a', '{}', 'a', '{}', 7, 'pack', 1, 'finished', '{}')")
	execT(t, s, "UPDATE slots SET state = 'needs_a_decision', active_download_id = 900")
	var asked []int64
	h := &SearchHandlers{Store: s, Queue: jobs.New(s, jobs.Options{}), RetryImport: func(_ context.Context, ids []int64, _ domain.Actor) map[int64]bool {
		out := map[int64]bool{}
		for _, id := range ids {
			asked = append(asked, id)
			out[id] = true
		}
		return out
	}}
	eps := episodes(t, s, ti.ID)
	for season, want := range map[int][]string{2: {"S01E03", "S01E04"}, 3: {"S02E01", "S02E02"}} {
		asked = nil
		js := orderSearch(t, h, s, ti.ID, sources.TitleSearchIn{Season: &season}, http.StatusAccepted)
		slices.Sort(asked)
		if !slices.Equal(asked, []int64{eps[want[0]].SlotID, eps[want[1]].SlotID}) || len(js) != 0 {
			t.Fatalf("order season %d: imports asked for %v, %d searches", season, asked, len(js))
		}
	}
}

package shows

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/library"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
	"github.com/HolyArrs/holyarrs/app/backend/internal/metadata"
)

// bleachLikeShow is a show whose TMDB seasons do not match a chosen order:
// TMDB season 1 holds order seasons 1 and 2, TMDB season 2 is order season 3.
func bleachLikeShow() metadata.Show {
	sh := metadata.Show{Source: "tmdb", Name: "Bleach Like", Year: 2004, Status: "ended", IDs: map[string]string{"tmdb": "30984"},
		Seasons: []metadata.Season{{Number: 1, Name: "Season 1"}, {Number: 2, Name: "Season 2"}}}
	day := time.Date(2004, 10, 5, 0, 0, 0, 0, time.UTC)
	for _, ep := range [][2]int{{1, 1}, {1, 2}, {1, 3}, {1, 4}, {2, 1}, {2, 2}} {
		d := day
		sh.Episodes = append(sh.Episodes, metadata.Episode{Season: ep[0], Number: ep[1], Name: "Episode", AirDate: &d, AirDay: d.Format("2006-01-02")})
		day = day.AddDate(0, 0, 7)
	}
	return sh
}

func seedBleachLike(t *testing.T) (*Service, *database.Store, mediafiles.Title) {
	t.Helper()
	s := open(t)
	src := &fakeShows{}
	sh := bleachLikeShow()
	src.set(sh, "tmdb:30984")
	ti := seedShow(t, s, sh, library.SeasonsAll)
	svc := showService(s, metadata.ShowSources{"tmdb": src})
	execT(t, s, "UPDATE titles SET episode_group_id = 'tvdb-order' WHERE id = ?", ti.ID)
	// Order seasons 1 and 2 share TMDB season 1; order season 3 is TMDB season 2.
	execT(t, s, `UPDATE items SET numbers = json_set(numbers, '$.alt_season', 1, '$.alt_episode', json_extract(numbers, '$.episode'))
		WHERE title_id = ? AND json_extract(numbers, '$.season') = 1 AND json_extract(numbers, '$.episode') <= 2`, ti.ID)
	execT(t, s, `UPDATE items SET numbers = json_set(numbers, '$.alt_season', 2, '$.alt_episode', json_extract(numbers, '$.episode') - 2)
		WHERE title_id = ? AND json_extract(numbers, '$.season') = 1 AND json_extract(numbers, '$.episode') > 2`, ti.ID)
	execT(t, s, `UPDATE items SET numbers = json_set(numbers, '$.alt_season', 3, '$.alt_episode', json_extract(numbers, '$.episode'))
		WHERE title_id = ? AND json_extract(numbers, '$.season') = 2`, ti.ID)
	return svc, s, ti
}

func orderSeason(t *testing.T, s *database.Store, id int64, n int) SeasonSummary {
	t.Helper()
	ss, err := Seasons(context.Background(), s.Read(), id, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range ss {
		if x.Number == n {
			return x
		}
	}
	t.Fatalf("no season %d in %+v", n, ss)
	return SeasonSummary{}
}

func partKeep(t *testing.T, s *database.Store, id int64, n int) bool {
	t.Helper()
	var on bool
	if err := s.Read().QueryRow("SELECT keep_up_to_date FROM parts WHERE title_id = ? AND kind = 'season' AND number = ?", id, n).Scan(&on); err != nil {
		t.Fatal(err)
	}
	return on
}

// Ticking an order season switches only that season's episodes, even when
// they share a stored TMDB season with another order season.
func TestTickOrderSeasonTouchesOnlyThatSeason(t *testing.T) {
	svc, s, ti := seedBleachLike(t)
	ctx := context.Background()
	if err := svc.TickSeason(ctx, ti.ID, 1, false, domain.System); err != nil {
		t.Fatal(err)
	}
	if err := svc.TickSeason(ctx, ti.ID, 2, false, domain.System); err != nil {
		t.Fatal(err)
	}
	if err := svc.TickSeason(ctx, ti.ID, 3, false, domain.System); err != nil {
		t.Fatal(err)
	}

	if err := svc.TickSeason(ctx, ti.ID, 2, true, domain.System); err != nil {
		t.Fatal(err)
	}
	eps := episodes(t, s, ti.ID)
	if eps["S01E01"].Keep || eps["S01E02"].Keep || !eps["S01E03"].Keep || !eps["S01E04"].Keep || eps["S02E01"].Keep || eps["S02E02"].Keep {
		t.Fatalf("order season 2 on: %+v", eps)
	}
	if !orderSeason(t, s, ti.ID, 2).KeepUpToDate || orderSeason(t, s, ti.ID, 1).KeepUpToDate || orderSeason(t, s, ti.ID, 3).KeepUpToDate {
		t.Fatalf("season switches after order season 2 on: 1=%v 2=%v 3=%v",
			orderSeason(t, s, ti.ID, 1).KeepUpToDate, orderSeason(t, s, ti.ID, 2).KeepUpToDate, orderSeason(t, s, ti.ID, 3).KeepUpToDate)
	}
	if !partKeep(t, s, ti.ID, 1) {
		t.Fatal("stored season 1 went off while order season 2 is kept")
	}

	if err := svc.TickSeason(ctx, ti.ID, 3, true, domain.System); err != nil {
		t.Fatal(err)
	}
	eps = episodes(t, s, ti.ID)
	if !eps["S02E01"].Keep || !eps["S02E02"].Keep || !eps["S01E03"].Keep || eps["S01E01"].Keep {
		t.Fatalf("order season 3 on: %+v", eps)
	}

	if err := svc.TickSeason(ctx, ti.ID, 2, false, domain.System); err != nil {
		t.Fatal(err)
	}
	eps = episodes(t, s, ti.ID)
	if eps["S01E03"].Keep || eps["S01E04"].Keep || !eps["S02E01"].Keep {
		t.Fatalf("order season 2 off: %+v", eps)
	}
	if orderSeason(t, s, ti.ID, 2).KeepUpToDate {
		t.Fatal("order season 2 still on")
	}
	if partKeep(t, s, ti.ID, 1) {
		t.Fatal("stored season 1 stayed on with no kept episodes")
	}
	if err := svc.TickSeason(ctx, ti.ID, 9, true, domain.System); !errors.Is(err, library.ErrNoSuchSeason) {
		t.Fatalf("missing order season: %v", err)
	}
}

// A show with no episode order still switches a whole stored season.
func TestTickSeasonNoOrderUnchanged(t *testing.T) {
	svc, s, _, _ := addShowService(t)
	ctx := context.Background()
	addShowFolder(t, s)
	id, _, err := svc.AddShow(ctx, "tmdb:100", ShowAddOptions{}, domain.System)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.TickSeason(ctx, id, 1, false, domain.System); err != nil {
		t.Fatal(err)
	}
	eps := episodes(t, s, id)
	if eps["S01E01"].Keep || eps["S01E02"].Keep || !eps["S02E01"].Keep {
		t.Fatalf("no-order season 1 off: %+v", eps)
	}
	if orderSeason(t, s, id, 1).KeepUpToDate || !orderSeason(t, s, id, 2).KeepUpToDate {
		t.Fatal("no-order season switches")
	}
	if err := svc.TickSeason(ctx, id, 1, true, domain.System); err != nil {
		t.Fatal(err)
	}
	eps = episodes(t, s, id)
	if !eps["S01E01"].Keep || !eps["S01E02"].Keep {
		t.Fatalf("no-order season 1 on: %+v", eps)
	}
	if err := svc.TickSeason(ctx, id, 9, true, domain.System); !errors.Is(err, library.ErrNoSuchSeason) {
		t.Fatalf("missing stored season: %v", err)
	}
}

// Deleting an order season takes only that season's episodes, not the
// rest of the stored TMDB season they sit in.
func TestDeleteOrderSeason(t *testing.T) {
	svc, s, ti := seedBleachLike(t)
	ctx := context.Background()
	two := 2
	p, err := svc.RemoveEpisodes(ctx, ti.ID, library.RemoveScope{Season: &two}, library.RemoveChoice{}, true, domain.System)
	if err != nil {
		t.Fatal(err)
	}
	if p.Scope != "season" || len(p.Episodes) != 2 {
		t.Fatalf("plan %+v", p)
	}
	eps := episodes(t, s, ti.ID)
	if !eps["S01E01"].Keep || !eps["S01E02"].Keep || eps["S01E03"].Keep || eps["S01E04"].Keep || !eps["S02E01"].Keep {
		t.Fatalf("after deleting order season 2: %+v", eps)
	}
	if !orderSeason(t, s, ti.ID, 1).KeepUpToDate || orderSeason(t, s, ti.ID, 2).KeepUpToDate {
		t.Fatal("order season switches after delete")
	}
	if !partKeep(t, s, ti.ID, 1) {
		t.Fatal("stored season 1 went off while order season 1 is still kept")
	}
	nine := 9
	if _, err := svc.RemoveEpisodes(ctx, ti.ID, library.RemoveScope{Season: &nine}, library.RemoveChoice{}, false, domain.System); !errors.Is(err, library.ErrNoSuchSeason) {
		t.Fatalf("missing order season delete: %v", err)
	}
}

// A specials season the source lists with no episodes yet keeps its switch.
func TestTickEmptySpecialsOfAnOrderedShow(t *testing.T) {
	svc, s, ti := seedBleachLike(t)
	execT(t, s, "INSERT INTO parts (title_id, kind, number, name, keep_up_to_date, created_at, updated_at, created_by, updated_by) SELECT id, 'season', 0, 'Specials', 0, created_at, updated_at, created_by, updated_by FROM titles WHERE id = ?", ti.ID)
	for _, keep := range []bool{true, false} {
		if err := svc.TickSeason(context.Background(), ti.ID, 0, keep, domain.System); err != nil {
			t.Fatal(err)
		}
		if got := orderSeason(t, s, ti.ID, 0).KeepUpToDate; got != keep {
			t.Fatalf("specials switch %v after setting %v", got, keep)
		}
	}
	if err := svc.TickSeason(context.Background(), ti.ID, 9, true, domain.System); !errors.Is(err, library.ErrNoSuchSeason) {
		t.Fatalf("season 9: %v", err)
	}
}

// With an order chosen its season numbers are not the stored ones, so the
// names of a stored season are neither set nor cleared by an order's number.
func TestOrderSeasonNamesStayPut(t *testing.T) {
	svc, s, ti := seedBleachLike(t)
	execT(t, s, `UPDATE parts SET other_names = '[{"name":"Blood War"}]' WHERE title_id = ? AND number = 2`, ti.ID)
	if err := svc.SetSeasonWords(context.Background(), ti.ID, 2, nil, domain.System); !errors.Is(err, library.ErrBadSeasonWords) {
		t.Fatalf("clearing on an ordered show: %v", err)
	}
	var left int
	if err := s.Read().QueryRow("SELECT count(*) FROM parts WHERE title_id = ? AND other_names LIKE '%Blood War%'", ti.ID).Scan(&left); err != nil || left != 1 {
		t.Fatalf("names left %d, %v", left, err)
	}
}

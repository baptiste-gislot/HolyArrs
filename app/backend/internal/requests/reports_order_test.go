package requests

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// Problem reports take a season as the show page numbers it: by the chosen
// episode order. TMDB season 2 here is order season 17, and TMDB S01E02 is
// order S02E01; TMDB S01E03 is outside the order.
func TestReportByOrderSeason(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	show := addCopies(t, r.st, "show", "Bleach", []mediafiles.Numbers{
		{Season: intp(1), Episode: intp(1), AltSeason: intp(1), AltEpisode: intp(1)},
		{Season: intp(1), Episode: intp(2), AltSeason: intp(2), AltEpisode: intp(1)},
		{Season: intp(1), Episode: intp(3)},
		{Season: intp(2), Episode: intp(1), AltSeason: intp(17), AltEpisode: intp(1)},
	}, []string{"HD"}, true)
	order := func(id any) {
		t.Helper()
		if err := r.st.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec("UPDATE titles SET episode_group_id = ? WHERE id = ?", id, show.title)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	order("g1")
	for _, c := range []struct {
		season *int
		item   int64
		kind   string
		where  string
	}{
		{intp(17), 0, "sound", "Season 17"},
		{intp(17), show.items[3], "sound", "S17E01"},
		{intp(2), show.items[1], "sound", "S02E01"},
		{nil, show.items[3], "picture", "S17E01"},
		{intp(1), show.items[2], "sound", "S01E03"},
	} {
		v, err := r.svc.Report(ctx, r.ana, ReportInput{TitleID: show.title, Season: c.season, ItemID: c.item, Kind: c.kind})
		if err != nil || v.Where != c.where {
			t.Errorf("%s: %q %v", c.where, v.Where, err)
		}
	}
	for _, in := range []ReportInput{
		{TitleID: show.title, Season: intp(9), Kind: "other"},
		{TitleID: show.title, Season: intp(2), ItemID: show.items[3], Kind: "other"},
	} {
		if _, err := r.svc.Report(ctx, r.ana, in); !errors.Is(err, ErrReportPart) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	order(nil)
	if v, err := r.svc.Report(ctx, r.ana, ReportInput{TitleID: show.title, Season: intp(2), ItemID: show.items[3], Kind: "other"}); err != nil || v.Where != "S02E01" {
		t.Errorf("without an order: %q %v", v.Where, err)
	}
}

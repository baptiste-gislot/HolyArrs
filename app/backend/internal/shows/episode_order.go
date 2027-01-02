package shows

import (
	"context"
	"strconv"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	"github.com/HolyArrs/holyarrs/app/backend/internal/library"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// groupSeasons summarises a show's seasons by its chosen episode order.
// Episodes the order leaves out are not counted in any season; specials
// keep their own season. A season keeps the name of the stored season
// with the same number, when there is one. Keep up to date is on when an
// episode of this order season is kept and its stored season is on, as a
// search needs both.
func groupSeasons(ctx context.Context, db database.Lister, titleID int64, now time.Time, parts []mediafiles.Part) ([]SeasonSummary, error) {
	rows, err := library.OrderEpisodeRows(ctx, db, titleID)
	if err != nil {
		return nil, err
	}
	byNumber := map[int]mediafiles.Part{}
	specials := int64(-1)
	storedOn := map[int64]bool{}
	for _, p := range parts {
		n := library.Deref(p.Number)
		byNumber[n] = p
		storedOn[p.ID] = p.KeepUpToDate
		if n == 0 {
			specials = p.ID
		}
	}
	out := []SeasonSummary{}
	index := map[int]int{}
	add := func(n int) int {
		if idx, ok := index[n]; ok {
			return idx
		}
		ss := SeasonSummary{Number: n, Name: "Season " + strconv.Itoa(n)}
		if p, ok := byNumber[n]; ok {
			ss.Name, ss.OtherNames, ss.Dropped = p.Name, p.OtherNames, p.DroppedAt != nil
		}
		index[n] = len(out)
		out = append(out, ss)
		return index[n]
	}
	if specials >= 0 {
		add(0)
	}
	for _, r := range rows {
		n := r.AltSeason
		switch {
		case n > 0:
		case r.PartID == specials:
			n = 0
		default:
			continue
		}
		idx := add(n)
		out[idx].tally(r.AirDate, r.AirDay, r.Keep, r.State, r.HasFile, now)
		out[idx].countGone(r.FileGone, r.Keep, r.State)
		out[idx].Issues = addStatusIssue(out[idx].Issues, r.State, r.Reason)
		if r.Keep && storedOn[r.PartID] {
			out[idx].KeepUpToDate = true
		}
	}
	// Specials listed with no episodes yet show their stored switch.
	if idx, ok := index[0]; ok && out[idx].Episodes == 0 {
		out[idx].KeepUpToDate = storedOn[specials]
	}
	return out, nil
}

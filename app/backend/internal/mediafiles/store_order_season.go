package mediafiles

import (
	"context"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
)

// OrderSeasonSQL is the condition for an episode of one season as the show
// page numbers it. With a chosen episode order that is the order's season
// (alt_season); specials stay season 0. Episodes the order leaves out are
// not in any of those seasons. Without an order it is TMDB's season.
func OrderSeasonSQL(grouped bool, alias string) string {
	col := "numbers"
	part := "part_id"
	if alias != "" {
		col = alias + ".numbers"
		part = alias + ".part_id"
	}
	if !grouped {
		return "json_extract(" + col + ", '$.season') = ?"
	}
	return `((? > 0 AND json_extract(` + col + `, '$.alt_season') = ?)
		OR (? = 0 AND COALESCE(json_extract(` + col + `, '$.alt_season'), 0) <= 0
			AND EXISTS (SELECT 1 FROM parts _ord WHERE _ord.id = ` + part + ` AND _ord.kind = 'season' AND _ord.number = 0)))`
}

// OrderSeasonArgs are the bind values for OrderSeasonSQL.
func OrderSeasonArgs[N int | int64](grouped bool, season N) []any {
	if !grouped {
		return []any{season}
	}
	return []any{season, season, season}
}

// OrderSeasonItems lists a show's episodes of one season as the page
// numbers it.
func OrderSeasonItems(ctx context.Context, q database.Lister, titleID int64, season int, grouped bool) ([]Item, error) {
	where := "title_id = ? AND kind = 'episode' AND " + OrderSeasonSQL(grouped, "")
	args := append([]any{titleID}, OrderSeasonArgs(grouped, season)...)
	return database.Select[Item](ctx, q, "items", where+" ORDER BY id", args...)
}

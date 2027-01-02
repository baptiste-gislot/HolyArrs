package library

import (
	"context"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// namesAndMinutes are a movie's names and its running time, 0 when not known
// or not read.
func (s *Service) namesAndMinutes(ctx context.Context, titleID int64) ([]string, int) {
	var t mediafiles.Title
	if database.Get(ctx, s.Store.Read(), "titles", titleID, &t) != nil {
		return nil, 0
	}
	items, _ := database.Select[mediafiles.Item](ctx, s.Store.Read(), "items", "title_id = ? AND kind = 'movie'", titleID)
	minutes := t.RuntimeMinutes
	if len(items) > 0 && items[0].Runtime != nil && *items[0].Runtime > 0 {
		minutes = *items[0].Runtime
	}
	return namesIn(t), minutes
}

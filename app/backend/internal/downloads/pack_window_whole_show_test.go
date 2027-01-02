package downloads

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

// A pack known by the show's name alone reads as a movie by itself. The kind
// the search stored says it is a pack, so only the episodes asked for are fetched.
func TestGrabPackWindowOfAWholeShow(t *testing.T) {
	w, m, slots := packWindowWorld(t, true)
	if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE releases SET name = '[GRP] Lab Show [WEB 1080p]', parsed = json_set(parsed, '$.kind', json('{"value":"complete"}')) WHERE id = ?`, w.relID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	id, err := m.Grab(context.Background(), w.slotID, w.relID, domain.System)
	if err != nil {
		t.Fatal(err)
	}
	if d := w.download(t, id); !slices.Equal(d.SlotIDs, slots[:2]) || len(d.PackFiles) != 4 || !d.PackFiles[1].On || d.PackFiles[2].On {
		t.Fatalf("slots %v pack %+v", d.SlotIDs, d.PackFiles)
	}
}

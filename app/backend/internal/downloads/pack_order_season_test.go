package downloads

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

// orderPack is a pack of TMDB season 1 with its first two episodes on. By the
// show's order E01 to E03 are season 1 and E04 is season 2.
func orderPack(t *testing.T) (*world, *Manager, int64, int64) {
	t.Helper()
	w, m, slots := packWindowWorld(t, true)
	id, err := m.Grab(context.Background(), w.slotID, w.relID, domain.System)
	if err != nil {
		t.Fatal(err)
	}
	finishWindow(t, w, id, slots[:2])
	var titleID int64
	_ = w.s.Read().QueryRow("SELECT title_id FROM items WHERE id = ?", w.download(t, id).PackFiles[0].Items[0]).Scan(&titleID)
	if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE titles SET episode_group_id = 'g1' WHERE id = ?", titleID); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE items SET numbers = json_set(numbers, '$.alt_season', CASE WHEN json_extract(numbers, '$.episode') = 4 THEN 2 ELSE 1 END,
			'$.alt_episode', CASE WHEN json_extract(numbers, '$.episode') = 4 THEN 1 ELSE json_extract(numbers, '$.episode') END) WHERE title_id = ?`, titleID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	w.fake.steps = nil
	return w, m, id, titleID
}

// Get next takes only the order season asked for, and the files it passed
// over can still be had afterwards.
func TestPackNextTakesOnlyTheOrderSeason(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		then func(m *Manager, id, titleID int64) (int, error)
	}{
		{"by its season", func(m *Manager, _, titleID int64) (int, error) {
			_, n, err := m.PackNext(ctx, titleID, 1, domain.System)
			return n, err
		}},
		{"by the pack", func(m *Manager, id, _ int64) (int, error) { return m.Widen(ctx, id, 2, domain.System) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, m, id, titleID := orderPack(t)
			if got, n, err := m.PackNext(ctx, titleID, 2, domain.System); err != nil || got != id || n != 1 {
				t.Fatalf("order season 2: %d %d %v", got, n, err)
			}
			if !slices.Equal(w.fake.steps, []string{"prio 3=1"}) {
				t.Fatalf("order season 2 switched on %v", w.fake.steps)
			}
			w.fake.steps = nil
			if n, err := c.then(m, id, titleID); err != nil || n != 1 || !slices.Equal(w.fake.steps, []string{"prio 2=1"}) {
				t.Fatalf("the file passed over: %d %v %v", n, err, w.fake.steps)
			}
		})
	}
}

// Season 0 is the specials, not every season.
func TestPackNextOnSpecials(t *testing.T) {
	ctx := context.Background()
	w, m, _, titleID := orderPack(t)
	if _, _, err := m.PackNext(ctx, titleID, 0, domain.System); !errors.Is(err, ErrNoPack) {
		t.Fatalf("specials with an order: %v", err)
	}
	if err := w.s.Write(ctx, func(tx *sql.Tx) error { _, err := tx.Exec("UPDATE titles SET episode_group_id = NULL"); return err }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.PackNext(ctx, titleID, 0, domain.System); !errors.Is(err, ErrNoPack) || len(w.fake.steps) != 0 {
		t.Fatalf("specials with no order: %v %v", err, w.fake.steps)
	}
}

func TestNextPackFiles(t *testing.T) {
	on := func(is ...int) []domain.PackFile {
		out := make([]domain.PackFile, 6)
		for _, i := range is {
			out[i].On = true
		}
		return out
	}
	two := 2
	for _, c := range []struct {
		name    string
		files   []domain.PackFile
		seasons []int
		season  *int
		want    []int
	}{
		{"one season goes on after the highest one on", on(1, 3), make([]int, 6), nil, []int{4, 5}},
		{"later files first, then a season passed over", on(0, 3), []int{1, 1, 1, 2, 2, 2}, nil, []int{4, 5, 1, 2}},
		{"one season only", on(0), []int{1, 1, 1, 2, 2, 2}, &two, []int{3, 4, 5}},
		{"one season after its own highest", on(0, 4), []int{1, 1, 1, 2, 2, 2}, &two, []int{5}},
	} {
		if got := nextPackFiles(c.files, c.seasons, c.season); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// With no order, a pack of the whole show still keeps to the season asked for.
func TestPackNextOfAWholeShowWithNoOrder(t *testing.T) {
	ctx := context.Background()
	w, m, _, titleID := orderPack(t)
	if err := w.s.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE titles SET episode_group_id = NULL"); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE items SET numbers = json_set(numbers, '$.season', 2) WHERE title_id = ? AND json_extract(numbers, '$.episode') = 4", titleID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, n, err := m.PackNext(ctx, titleID, 2, domain.System); err != nil || n != 1 || !slices.Equal(w.fake.steps, []string{"prio 3=1"}) {
		t.Fatalf("season 2: %d %v %v", n, err, w.fake.steps)
	}
}

// A file of two episodes is had for the season either of them is in.
func TestPackNextTakesATwoEpisodeFileOfTwoSeasons(t *testing.T) {
	ctx := context.Background()
	w, m, id, titleID := orderPack(t)
	if err := w.s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE downloads SET pack_files = json_remove(json_set(pack_files, '$[2].items', json_array(
			json_extract(pack_files, '$[2].items[0]'), json_extract(pack_files, '$[3].items[0]'))), '$[3]') WHERE id = ?`, id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, n, err := m.PackNext(ctx, titleID, 2, domain.System); err != nil || n != 1 || !slices.Equal(w.fake.steps, []string{"prio 2=1"}) {
		t.Fatalf("order season 2: %d %v %v", n, err, w.fake.steps)
	}
}

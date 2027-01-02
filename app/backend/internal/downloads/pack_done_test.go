package downloads

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

// donePack is a finished season pack that took E02 only, with E01 behind it
// wanted again. E03 is still to come when ahead is set, E04 never is. The pack
// is set to leave with its files once seeding is done, and it is done.
func donePack(t *testing.T, ahead bool) (*world, *Manager, int64, []int64) {
	t.Helper()
	w, m, slots := packWindowWorld(t, true)
	id, err := m.Grab(context.Background(), w.slotID, w.relID, domain.System)
	if err != nil {
		t.Fatal(err)
	}
	finishWindow(t, w, id, slots[:2])
	w.fake.set(hash, map[string]any{"state": "stoppedUP", "ratio": 3, "content_path": "/data/downloads/complete/Lab.Show.S01.1080p"})
	w.exec(t, `UPDATE downloaders SET after_import = 'remove', seed_goal = '{"ratio":2,"delete_files":true}'`)
	w.exec(t, "UPDATE downloads SET progress = 1, pack_files = json_set(pack_files, '$[0].on', json('false')), slot_ids = ?", jsonIDs(slots[1:2]))
	w.exec(t, "UPDATE slots SET state = 'wanted', chosen_release_id = NULL WHERE id = ?", slots[0])
	w.exec(t, "UPDATE slots SET state = 'in_library' WHERE id = ?", slots[3])
	if !ahead {
		w.exec(t, "UPDATE slots SET state = 'in_library' WHERE id = ?", slots[2])
	}
	w.exec(t, `INSERT INTO imports (download_id, state, plan, from_path, kind, mode, created_at, created_by, updated_at, updated_by)
		VALUES (?, 'done', '[]', '/x', 'episodes', 'auto', '2026-01-01T00:00:00Z', '{}', '2026-01-01T00:00:00Z', '{}')`, id)
	m.Forget(w.download(t, id).DownloaderID)
	w.fake.steps = nil
	return w, m, id, slots
}

// While a pack is still in the Downloader, a grab of the same torrent for an
// episode behind leaves it alone: nothing is added, switched, stopped or
// removed. Once it has left, the same torrent can be taken again (#3620).
func TestPackStillThereIsLeftAloneByAnotherGrab(t *testing.T) {
	ctx := context.Background()
	for _, known := range []bool{true, false} {
		t.Run(fmt.Sprintf("hash known %v", known), func(t *testing.T) {
			w, m, id, slots := donePack(t, true)
			if !known { // only the magnet link names it
				w.exec(t, "UPDATE releases SET info_hash = NULL, link_ref = ?", "magnet:?xt=urn:btih:"+hash)
			}
			choose := func() {
				w.exec(t, "UPDATE slots SET state = 'chosen', chosen_release_id = ? WHERE id = ?", w.relID, slots[0])
			}
			choose()
			w.fake.prioFails = true // taken over, this would delete it
			before := w.download(t, id)
			_, err := m.Grab(ctx, slots[0], w.relID, domain.System)
			if h, ok := takenHash(err); !ok || h != hash {
				t.Fatalf("the grab: %v", err)
			}
			if d := w.download(t, id); len(w.fake.steps) != 0 || !reflect.DeepEqual(d, before) {
				t.Fatalf("the pack was touched: %v\n%+v\n%+v", w.fake.steps, before, d)
			}
			if live, err := m.LiveTorrents(ctx); err != nil || live[hash] != w.relID {
				t.Fatalf("a search would pick it: %v %v", live, err)
			}
			w.fake.prioFails = false
			w.exec(t, "UPDATE slots SET state = 'in_library' WHERE id = ?", slots[2])
			m.cleanSeeded(ctx)
			if d := w.download(t, id); d.State != "cleaned" || !slices.Equal(w.fake.deleted, []string{hash + "|true"}) {
				t.Fatalf("not removed after seeding: %s %v", d.State, w.fake.deleted)
			}
			if live, err := m.LiveTorrents(ctx); err != nil || len(live) != 0 {
				t.Fatalf("still held after it left: %v %v", live, err)
			}
			w.fake.drop(hash)
			w.fake.steps = nil
			w.fake.files[hash] = packFiles()
			if _, err := m.Grab(ctx, slots[0], w.relID, domain.System); err != nil || !slices.Contains(w.fake.steps, "prio 0=1") || len(w.fake.deleted) != 1 {
				t.Fatalf("taken again: %v, steps %v", err, w.fake.steps)
			}
		})
	}
}

// The clean-up runs while "Get the next episodes" switches on the last episode
// still to come: the pack then looks done, but it must stay (#3620).
func TestSeedCleanupWaitsForWiden(t *testing.T) {
	w, m, id, slots := donePack(t, true)
	ctx := context.Background()
	var wg sync.WaitGroup
	var first sync.Once
	w.fake.prioWait = func() {
		first.Do(func() {
			wg.Add(1)
			go func() { defer wg.Done(); m.cleanSeeded(ctx) }()
			time.Sleep(500 * time.Millisecond)
		})
	}
	n, err := m.Widen(ctx, id, 1, domain.System)
	wg.Wait()
	if err != nil || n != 1 || len(w.fake.deleted) != 0 {
		t.Fatalf("widen %d %v, deleted %v", n, err, w.fake.deleted)
	}
	if d := w.download(t, id); d.State != "downloading" || d.CleanedAt != nil || !slices.Contains(d.SlotIDs, slots[2]) {
		t.Fatalf("the pack: %s %v %v", d.State, d.CleanedAt, d.SlotIDs)
	}
}

// A pack already let go is not switched on again while its removal is pending.
func TestWidenLeavesACleanedPack(t *testing.T) {
	w, m, id, _ := donePack(t, true)
	w.exec(t, "UPDATE downloads SET state = 'cleaned', removal_pending = 1 WHERE id = ?", id)
	if n, err := m.Widen(context.Background(), id, 1, domain.System); !errors.Is(err, ErrNoPack) || n != 0 || len(w.fake.steps) != 0 {
		t.Fatalf("widen %d %v %v", n, err, w.fake.steps)
	}
}

// The next episode being searched right now, or about to be tried again, keeps
// the pack; the episode behind never does.
func TestSeedCleanupKeepsAPackWithEpisodesToCome(t *testing.T) {
	for state, stays := range map[string]bool{"wanted": true, "searching": true, "failed": true, "in_library": false} {
		w, m, id, slots := donePack(t, true)
		w.exec(t, "UPDATE slots SET state = ? WHERE id = ?", state, slots[2])
		m.cleanSeeded(context.Background())
		if d := w.download(t, id); (d.State == "finished") != stays || (len(w.fake.deleted) == 0) != stays {
			t.Errorf("E03 %s: %s %v", state, d.State, w.fake.deleted)
		}
	}
}

// A done pack moves to the category after import. An episode wanted later is
// still switched on in it there, followed and handed to import.
func TestWidenAfterTheCategoryMove(t *testing.T) {
	w, m, id, slots := donePack(t, false)
	ctx := context.Background()
	w.exec(t, "UPDATE downloaders SET after_import = 'leave', category_after_import = 'done'")
	m.Forget(w.download(t, id).DownloaderID)
	m.MoveAfterImport(ctx, id)
	if !slices.ContainsFunc(w.fake.steps, func(s string) bool { return strings.HasPrefix(s, "setCategory") }) {
		t.Fatalf("not moved: %v", w.fake.steps)
	}
	w.fake.set(hash, map[string]any{"category": "done"}) // the fake records the move only
	w.exec(t, "UPDATE slots SET state = 'wanted' WHERE id = ?", slots[2])
	if n, err := m.Widen(ctx, id, 1, domain.System); err != nil || n != 1 {
		t.Fatalf("widen %d %v", n, err)
	}
	w.fake.set(hash, map[string]any{"state": "downloading", "progress": 0.5})
	if _, err := m.SyncOnce(ctx); err != nil || w.download(t, id).State != "downloading" {
		t.Fatalf("not followed: %v %s", err, w.download(t, id).State)
	}
	w.finshed = nil
	w.fake.set(hash, map[string]any{"state": "stalledUP", "progress": 1})
	if _, err := m.SyncOnce(ctx); err != nil || !slices.Contains(w.finshed, id) {
		t.Fatalf("not handed to import: %v %v", err, w.finshed)
	}
}

// The same for an episode the pack itself brought, deleted and wanted again.
func TestPackStillThereIsLeftAloneForItsOwnEpisode(t *testing.T) {
	w, m, id, slots := donePack(t, true)
	w.exec(t, "UPDATE slots SET state = 'chosen', chosen_release_id = ? WHERE id = ?", w.relID, slots[1])
	before := w.download(t, id)
	_, err := m.Grab(context.Background(), slots[1], w.relID, domain.System)
	if _, ok := takenHash(err); !ok || len(w.fake.steps) != 0 || !reflect.DeepEqual(w.download(t, id), before) {
		t.Fatalf("the grab: %v, steps %v", err, w.fake.steps)
	}
}

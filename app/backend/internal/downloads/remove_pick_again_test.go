package downloads

import (
	"context"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
	"github.com/HolyArrs/holyarrs/app/backend/internal/sources"
)

func TestRemoveWithoutBlockingLetsTheReleaseBePickedAgain(t *testing.T) {
	for _, state := range []string{"downloading", "stalled", "paused"} {
		t.Run(state, func(t *testing.T) {
			w, m := setup(t)
			letChange(t, m)
			id := grabbed(t, w, m)
			w.exec(t, "UPDATE downloads SET state = ? WHERE id = ?", state, id)
			if err := m.Remove(context.Background(), id, RemoveChoice{InClient: InClientRemove}, luis, "luis"); err != nil {
				t.Fatal(err)
			}
			// The release lists offer Pick for every state but chosen.
			r := w.release(t)
			if r.State != "passed_over" {
				t.Fatalf("release %s, want passed_over", r.State)
			}
			// Only a person or a new search takes it again, not a feed check.
			if r.Verdict["removed_by_hand"] != true {
				t.Fatalf("not marked as removed by hand: %v", r.Verdict)
			}
			if _, err := (&sources.Searcher{Store: w.s}).Choose(context.Background(), w.relID, w.slotID, false, luis); err != nil {
				t.Fatalf("pick again: %v", err)
			}
			if r, sl := w.release(t), w.slot(t); r.State != "chosen" || sl.State != mediafiles.SlotChosen {
				t.Fatalf("release %s slot %s after picking again", r.State, sl.State)
			}
		})
	}
}

func TestRemoveKeepsAnImportedReleaseChosen(t *testing.T) {
	w, m := setup(t)
	letChange(t, m)
	id := grabbed(t, w, m)
	w.exec(t, "UPDATE downloads SET state = 'finished' WHERE id = ?", id)
	w.exec(t, "UPDATE slots SET state = 'in_library' WHERE id = ?", w.slotID)
	if err := m.Remove(context.Background(), id, RemoveChoice{}, luis, "luis"); err != nil {
		t.Fatal(err)
	}
	if r := w.release(t); r.State != "chosen" {
		t.Fatalf("release %s, want chosen", r.State)
	}
}

func TestRemoveKeepsAReleaseAnotherDownloadUsesChosen(t *testing.T) {
	w, m := setup(t)
	letChange(t, m)
	id := grabbed(t, w, m)
	other := w.oldRow(t, w.download(t, id).DownloaderID, "0123456789abcdef0123456789abcdef01234567", "downloading")
	w.exec(t, "UPDATE downloads SET release_id = ? WHERE id = ?", w.relID, other)
	if err := m.Remove(context.Background(), id, RemoveChoice{InClient: InClientRemove}, luis, "luis"); err != nil {
		t.Fatal(err)
	}
	if r := w.release(t); r.State != "chosen" {
		t.Fatalf("release %s, want chosen", r.State)
	}
}

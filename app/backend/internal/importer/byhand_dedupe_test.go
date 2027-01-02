package importer

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

func TestImportByHandRefusesSecondFileForSameSlot(t *testing.T) {
	for _, tc := range []struct {
		name    string
		replace bool
		why     string
	}{
		{name: "without replace", replace: false, why: "this already has a file; replace it or pick another Version"},
		{name: "with replace", replace: true, why: "another file in this import already went to this item"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := showSetup(t, []int{1}, ep(1))
			if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
				_, err := tx.Exec("UPDATE slots SET state = 'wanted', chosen_release_id = NULL WHERE id = ?", w.slots[1])
				return err
			}); err != nil {
				t.Fatal(err)
			}
			first := filepath.Join(w.dl, "Copper.Valley.S01E01.1080p.WEB-DL.H264-GRP.mkv")
			second := filepath.Join(w.dl, "Copper.Valley.S01E01.2160p.WEB-DL.H265-GRP.mkv")
			write(t, first, 2048)
			write(t, second, 4096)

			im := &Importer{Store: w.s, SavePath: w.dl}
			rs, err := im.ImportByHand(context.Background(), []ByHandItem{
				{Path: first, SlotID: w.slots[1], Replace: tc.replace},
				{Path: second, SlotID: w.slots[1], Replace: tc.replace},
			}, domain.System)
			if err != nil {
				t.Fatalf("ImportByHand: %v", err)
			}
			if len(rs) != 2 {
				t.Fatalf("got %d results, want 2", len(rs))
			}
			if rs[0].Outcome != "placed" {
				t.Fatalf("first result = %+v, want placed", rs[0])
			}
			if rs[1].Outcome != "refused" {
				t.Fatalf("second result = %+v, want refused", rs[1])
			}
			if rs[1].Error != tc.why {
				t.Fatalf("second error = %q, want %q", rs[1].Error, tc.why)
			}
		})
	}
}

// A title with a second Version: the scan keeps to the main one and says there
// are more, and a watched folder fills only the main one, whatever the quality.
func TestByHandTitleWithTwoVersions(t *testing.T) {
	w := showSetup(t, []int{1}, ep(1))
	ctx := context.Background()
	drop := t.TempDir()
	hd := filepath.Join(drop, "Copper.Valley.S01E01.1080p.WEB-DL.H264-GRP.mkv")
	uhd := filepath.Join(drop, "Copper.Valley.S01E01.2160p.WEB-DL.H265-GRP.mkv")
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{hd, uhd} {
		write(t, p, 2048)
		_ = os.Chtimes(p, old, old)
	}
	if _, err := SaveWatchFolders(ctx, w.s, []string{drop}, domain.System); err != nil {
		t.Fatal(err)
	}
	im := &Importer{Store: w.s}
	guesses := func(more bool) {
		t.Helper()
		sc, err := im.ScanByHand(ctx, drop)
		if err != nil || len(sc.Files) != 2 {
			t.Fatalf("scan: %+v, %v", sc, err)
		}
		for _, f := range sc.Files {
			if f.Guess.SlotID != w.slots[1] || f.Guess.MoreVersions != more {
				t.Fatalf("%s: %+v, want the main Version's Slot and more = %v", f.Name, f.Guess, more)
			}
		}
	}
	if err := w.s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE slots SET state = 'wanted', chosen_release_id = NULL")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	guesses(false)
	if err := w.s.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO versions (title_id, label, pick_rules_id, library_folder_id, folder_name, is_main, created_at, created_by, updated_at, updated_by)
			SELECT title_id, '4K', pick_rules_id, library_folder_id, folder_name || ' 4K', 0, created_at, created_by, updated_at, updated_by FROM versions`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO slots (item_id, version_id, state, created_at, created_by, updated_at, updated_by)
			SELECT item_id, (SELECT max(id) FROM versions), 'wanted', created_at, created_by, updated_at, updated_by FROM slots`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	guesses(true)
	if err := im.WatchPass(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(hd); !os.IsNotExist(err) {
		t.Fatal("the first file should have moved into the main Version")
	}
	if _, err := os.Stat(uhd); err != nil {
		t.Fatal("the second file should have stayed")
	}
	var filled, other int
	if err := w.s.Read().QueryRow("SELECT count(*), coalesce(sum(id != ?), 0) FROM slots WHERE file_id IS NOT NULL", w.slots[1]).Scan(&filled, &other); err != nil || filled != 1 || other != 0 {
		t.Fatalf("%d Slots filled, %d of them not the main Version's, %v", filled, other, err)
	}
}

package importer

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// A download whose video ends in .divx is imported; the ending is written in lower case.
func TestPlanDivxFile(t *testing.T) {
	for _, ext := range []string{".divx", ".DIVX"} {
		dl, lib := t.TempDir(), t.TempDir()
		write(t, filepath.Join(dl, relName+ext), 1000)
		cands, err := Scan(dl)
		if err != nil {
			t.Fatal(err)
		}
		steps := Plan(cands, target(lib))
		if len(steps) != 1 || steps[0].Method != "hardlink" || filepath.Ext(steps[0].TargetPath) != ".divx" {
			t.Fatalf("%s: %+v", ext, steps)
		}
	}
	if !IsVideo(".divx") || !IsMedia(".divx") {
		t.Fatal(".divx is not a video")
	}
}

// A file named only by a running number is placed whatever case its ".divx" has.
func TestPlanDivxRunningNumber(t *testing.T) {
	show := ShowTarget{LibraryPath: t.TempDir(), FolderName: "Mashle", Show: mediafiles.TitleRef{Name: "Mashle"}, Order: mediafiles.OrderAired,
		Episodes: []Episode{{Ref: mediafiles.EpisodeRef{ItemID: 5, Season: 1, Episode: 5, Absolute: 5}, SlotID: 15, Wanted: true}}}
	for _, name := range []string{"[G] Mashle - 05.divx", "[G] Mashle - 05.DIVX", "Mashle - 05.DivX"} {
		s := PlanEpisodes([]Candidate{{Path: "/dl/" + name, Size: 1 << 30}}, show)[0]
		if s.Method != "hardlink" || filepath.Ext(s.TargetPath) != ".divx" {
			t.Errorf("%s: %s %v %q", name, s.Method, s.Why, s.TargetPath)
		}
	}
}

// Import by hand guesses the episode of such a file too.
func TestByHandDivxRunningNumber(t *testing.T) {
	w := showSetup(t, nil)
	if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE items SET numbers = json_set(numbers, '$.absolute', json_extract(numbers, '$.episode'))")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	loose := t.TempDir()
	write(t, filepath.Join(loose, "[G] Copper Valley - 02.DIVX"), 2048)
	sc, err := (&Importer{Store: w.s, SavePath: loose}).ScanByHand(context.Background(), loose)
	if err != nil || len(sc.Files) != 1 {
		t.Fatalf("scan %+v %v", sc, err)
	}
	if g := sc.Files[0].Guess; g.SlotID != w.slots[2] {
		t.Fatalf("guess %+v", g)
	}
}

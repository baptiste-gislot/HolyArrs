package importer

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// pieceTarget is season 21 as TVDB counts it: 194 episodes, running numbers
// 892 to 1085.
func pieceTarget() ShowTarget {
	var eps []Episode
	for n := 1; n <= 194; n++ {
		eps = append(eps, Episode{SlotID: int64(n), Wanted: true,
			Ref: mediafiles.EpisodeRef{ItemID: int64(n), Season: 21, Episode: n, Absolute: 891 + n}})
	}
	return ShowTarget{LibraryPath: "/lib", FolderName: "One Piece (1999)", Show: mediafiles.TitleRef{Name: "One Piece", Year: 1999},
		Order: mediafiles.OrderAired, Episodes: eps, ReleaseName: "One Piece S21 Multi Webdl1080p"}
}

// A pack may put each episode's running number in front of the show's name.
func TestPlanRunningNumberInFront(t *testing.T) {
	var files []Candidate
	for n := 1; n <= 194; n++ {
		files = append(files, Candidate{Size: 1000, Path: fmt.Sprintf("/dl/p/%04d One Piece S21E%03d Multi ''Ennemis ou alliés Luffy et Yamato'' ... Webdl1080p ! 2021.mkv", 891+n, n)})
	}
	for i, s := range PlanEpisodes(files, pieceTarget()) {
		if want := fmt.Sprintf("S21E%02d", i+1); s.Method != "hardlink" || len(s.TargetSlotIDs) != 1 || s.TargetSlotIDs[0] != int64(i+1) || !strings.Contains(s.TargetPath, want) {
			t.Fatalf("%s: %+v", s.SourceFile, s)
		}
	}
}

// The number in front is set aside only when it is the running number of the
// episode named after it.
func TestPlanNumberInFrontThatDisagrees(t *testing.T) {
	for name, slot := range map[string]int64{
		"0991 One Piece S21E100.mkv":         100,
		"0991.One.Piece.S21E100.1080p.mkv":   100,
		"0991 - One Piece S21E100.mkv":       100,
		"0991 One Piece S21E100E101.mkv":     100,
		"1085 One Piece S21E194.mkv":         194,
		"0990 One Piece S21E100.mkv":         0,
		"0100 One Piece S21E100.mkv":         0,
		"1991 One Piece S21E100.mkv":         0,
		"0991 One Piece S21E099E100.mkv":     0,
		"0991 Other Piece S21E100.mkv":       0,
		"0991 One Piece Film S21E100.mkv":    0,
		"0991 One Piece.mkv":                 0,
		"0991 One Piece S21.mkv":             0,
		"99999991 One Piece S21E100.mkv":     0,
		"0991 One Piece S00E100.mkv":         0,
		"[Grp] 0991 One Piece - 100 [x].mkv": 0,
		"[Grp] 0991 One Piece S21E100.mkv":   100,
		"[Grp] 0990 One Piece S21E100.mkv":   0,
	} {
		s := PlanEpisodes([]Candidate{{Path: "/dl/p/" + name, Size: 1}}, pieceTarget())[0]
		got := int64(0)
		if s.Method == "hardlink" {
			got = s.TargetSlotIDs[0]
		}
		if got != slot {
			t.Errorf("%s: slot %d, want %d (%+v)", name, got, slot, s)
		}
	}
}

// Another show in the Library whose name starts with the number keeps its file.
func TestPlanNumberInFrontOfAnotherShow(t *testing.T) {
	tgt := pieceTarget()
	tgt.Others = []mediafiles.TitleRef{{ID: 2, Name: "0991 One Piece", Kind: "show"}}
	if s := PlanEpisodes([]Candidate{{Path: "/dl/p/0991 One Piece S21E100.mkv", Size: 1}}, tgt)[0]; s.Method == "hardlink" {
		t.Fatalf("taken from the other show: %+v", s)
	}
}

// The whole import places such a pack, and leaves the file whose number
// disagrees for a person.
func TestImportRunningNumberInFront(t *testing.T) {
	var files []string
	for _, n := range []string{"0001 Copper Valley S01E01", "0002 Copper Valley S01E02", "0009 Copper Valley S01E03"} {
		files = append(files, n+" Multi ''Titre'' Webdl1080p ! 2021.mkv")
	}
	w := showSetup(t, []int{1, 2, 3}, files...)
	imp, err := (&Importer{Store: w.s}).Import(context.Background(), w.dlID, false, domain.System)
	if err != nil || imp.State != "partly_done" {
		t.Fatalf("%v %+v", err, imp)
	}
	for n := 1; n <= 2; n++ {
		sl := w.slot(t, n)
		if sl.FileID == nil {
			t.Fatalf("E%d not placed: %+v %+v", n, sl, imp.Plan)
		}
		if f := w.file(t, *sl.FileID); !strings.Contains(f.RelativePath, fmt.Sprintf("Copper Valley - S01E0%d", n)) {
			t.Fatalf("E%d file %+v", n, f)
		}
	}
	if sl := w.slot(t, 3); sl.FileID != nil {
		t.Fatalf("E03 filled by a file whose numbers disagree: %+v", sl)
	}
}

// One or two digits count with a zero in front. A bare "9" is left as part of
// the name: "9 Lives" is not episode 9 of "Lives". And a show called by a
// number keeps its name.
func TestPlanShortNumberInFront(t *testing.T) {
	for _, c := range []struct {
		show, file string
		abs        int // running number of S01E09
		placed     bool
	}{
		{"Lives", "09 Lives S01E09.mkv", 9, true},
		{"Lives", "009 - Lives S01E09.mkv", 9, true},
		{"Lives", "08 Lives S01E09.mkv", 9, false},
		{"Lives", "9 Lives S01E09.mkv", 9, false},
		{"Lives", "90 Lives S01E09.mkv", 90, false},
		{"100", "100 S01E09.mkv", 100, true},
	} {
		tgt := ShowTarget{LibraryPath: "/lib", FolderName: c.show, Show: mediafiles.TitleRef{Name: c.show}, Order: mediafiles.OrderAired,
			Episodes: []Episode{{SlotID: 1, Wanted: true, Ref: mediafiles.EpisodeRef{ItemID: 1, Season: 1, Episode: 9, Absolute: c.abs}}}}
		if s := PlanEpisodes([]Candidate{{Path: "/dl/p/" + c.file, Size: 1}}, tgt)[0]; (s.Method == "hardlink") != c.placed {
			t.Errorf("%s for %s: %+v", c.file, c.show, s)
		}
	}
}

// A pack refused before (here: while the show had another name) is placed whole
// by "Import again", which wakes its episodes the way the button does.
func TestImportAgainPlacesWholePackNumberedInFront(t *testing.T) {
	var eps []int
	var files []string
	for n := 1; n <= 194; n++ {
		eps = append(eps, n)
		files = append(files, fmt.Sprintf("%04d Copper Valley S01E%03d Multi ''Ennemis ou alliés'' ... Webdl1080p ! 2021.mkv", n, n))
	}
	w := showSetup(t, eps, files...)
	ctx := context.Background()
	rename := func(name string) {
		if err := w.s.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec("UPDATE titles SET name = ?", name)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	im := &Importer{Store: w.s}
	rename("Elsewhere")
	if imp, err := im.Import(ctx, w.dlID, false, domain.System); err != nil || imp.State != "failed" {
		t.Fatalf("%v %+v", err, imp)
	}
	rename("Copper Valley")
	for _, n := range eps {
		sl := w.slot(t, n)
		if sl.State != mediafiles.SlotNeedsADecision || sl.LastReason == nil || !CanImportAgain(*sl.LastReason) {
			t.Fatalf("E%d %+v", n, sl)
		}
		if err := w.s.Write(ctx, func(tx *sql.Tx) error {
			return mediafiles.MoveSlotTx(tx, sl.ID, mediafiles.SlotImporting, *sl.LastReason, domain.System)
		}); err != nil {
			t.Fatal(err)
		}
	}
	if imp, err := im.Import(ctx, w.dlID, false, domain.System); err != nil || imp.State != "done" {
		t.Fatalf("%v %+v", err, imp)
	}
	for _, n := range eps {
		if w.slot(t, n).FileID == nil {
			t.Fatalf("E%d not placed", n)
		}
	}
}

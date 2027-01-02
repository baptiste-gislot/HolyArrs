package importer

import (
	"context"
	"database/sql"
	"testing"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// The files of a pack whose own name gives no season are placed by theirs.
func TestPlanWholeShowPack(t *testing.T) {
	const pack = "[RUbaDUB] Dungeon People (Complete) (1080p) (Dual Audio)"
	ns := mediafiles.NamingDefaults()
	tgt := ShowTarget{LibraryPath: "/lib", FolderName: "Dungeon People", Show: mediafiles.TitleRef{ID: 1, Name: "Dungeon People"},
		Order: mediafiles.OrderAired, Naming: &ns, ReleaseName: pack, Episodes: []Episode{
			{Ref: mediafiles.EpisodeRef{ItemID: 1, Season: 1, Episode: 1, Absolute: 1}, Name: "One", SlotID: 11, Wanted: true},
			{Ref: mediafiles.EpisodeRef{ItemID: 2, Season: 1, Episode: 2, Absolute: 2}, Name: "Two", SlotID: 12, Wanted: true},
		}}
	for _, files := range [][]string{
		{"[RUbaDUB] Dungeon People - 01 (1080p).mkv", "[RUbaDUB] Dungeon People - 02 (1080p).mkv"},
		{"Dungeon People - S01E01 - One.mkv", "Dungeon People - S01E02 - Two.mkv"},
	} {
		steps := PlanEpisodes([]Candidate{{Path: "/dl/" + pack + "/" + files[0], Size: 1}, {Path: "/dl/" + pack + "/" + files[1], Size: 1}}, tgt)
		for i, slot := range []int64{11, 12} {
			if s := steps[i]; s.Method != "hardlink" || len(s.TargetSlotIDs) != 1 || s.TargetSlotIDs[0] != slot {
				t.Errorf("%s: %+v", files[i], s)
			}
		}
	}
}

// Grabbed for one episode, such a pack is still a pack: a file smaller than
// its name says is taken as what it is.
func TestImportWholeShowPackForOneEpisode(t *testing.T) {
	w := mixedPack(t, true)
	if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE releases SET name = '[HOLYARRS] Copper Valley (Complete) (WEB 1080p H264)'"); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE slots SET state = 'in_library' WHERE id = ?", w.slots[2]); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE downloads SET slot_ids = json_array(?)", w.slots[1])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	imp, err := (&Importer{Store: w.s}).Import(context.Background(), w.dlID, false, domain.System)
	if err != nil {
		t.Fatal(err)
	}
	if sl := w.slot(t, 1); sl.FileID == nil {
		t.Fatalf("E1 slot %+v, import %+v", sl, imp.Plan)
	}
}

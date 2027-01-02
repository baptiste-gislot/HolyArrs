package importer

import (
	"path/filepath"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
)

// CutOff is a title whose upgrade was cut off, for tests outside this package.
type CutOff struct {
	Store                                *database.Store
	Lib, OldRel                          string
	OldID, VersionID, SlotID, DownloadID int64
}

// CutOffUpgrade runs a real movie upgrade and stops it at stage. The better
// copy gets the old one's name when sameName is set.
func CutOffUpgrade(t *testing.T, sameName bool, stage string) CutOff {
	t.Helper()
	old := oldSameName
	if !sameName {
		old = "Dune - Part Two (2024) 720p WEB"
	}
	w, _, id := upgradeWorld(t, properName, properName, old)
	heldSQL(t, w, "UPDATE slots SET active_download_id = ?", w.dlID)
	cutShort(t, w, stage)
	return CutOff{Store: w.s, Lib: w.lib, OldRel: movieFile(t, w, id).RelativePath, OldID: id, VersionID: w.vID, SlotID: w.slotID, DownloadID: w.dlID}
}

// CutOffEpisode is CutOffUpgrade for one episode, whose better copy gets the
// old one's name.
func CutOffEpisode(t *testing.T, stage string) CutOff {
	t.Helper()
	w := showSetup(t, []int{1}, ep(1))
	id, rel := oldAt(t, w.s, w.lib, targets(t, w.s, w.dlID)[0].TargetPath, w.vID, w.slots[1], 100)
	cutImport(t, w.s, w.dlID, stage)
	return CutOff{Store: w.s, Lib: w.lib, OldRel: rel, OldID: id, VersionID: w.vID, SlotID: w.slots[1], DownloadID: w.dlID}
}

// CutOffTrack is CutOffEpisode for one track of an album.
func CutOffTrack(t *testing.T, stage string) CutOff {
	t.Helper()
	w := albumSetup(t, 1, "01 - Dawn.flac")
	var vID int64
	if err := w.s.Read().QueryRow("SELECT version_id FROM slots WHERE id = ?", w.slots[0]).Scan(&vID); err != nil {
		t.Fatal(err)
	}
	id, rel := oldAt(t, w.s, w.lib, targets(t, w.s, w.dlID)[0].TargetPath, vID, w.slots[0], 100)
	cutImport(t, w.s, w.dlID, stage)
	return CutOff{Store: w.s, Lib: w.lib, OldRel: rel, OldID: id, VersionID: vID, SlotID: w.slots[0], DownloadID: w.dlID}
}

// UpgradeWorld is a movie upgrade ready to import: dl holds the new video
// file.mkv and the Library the old copy old.mkv.
func UpgradeWorld(t *testing.T, file, old string) (st *database.Store, lib, dl string, dlID, oldID int64) {
	t.Helper()
	w, _, id := upgradeWorld(t, file, file, old)
	return w.s, w.lib, w.dl, w.dlID, id
}

// EpisodeCopy is one episode of a pack upgrade: the downloaded video, where
// it goes and the old File there.
type EpisodeCopy struct {
	Video, Target string
	OldID         int64
}

// PackUpgradeWorld is a pack upgrade of the first n episodes ready to import,
// each old copy under the name the new one gets.
func PackUpgradeWorld(t *testing.T, n int) (st *database.Store, lib string, dlID int64, copies []EpisodeCopy) {
	t.Helper()
	var eps []int
	var files []string
	for i := 1; i <= n; i++ {
		eps, files = append(eps, i), append(files, ep(i))
	}
	w := showSetup(t, eps, files...)
	for i, step := range targets(t, w.s, w.dlID) {
		id, _ := oldAt(t, w.s, w.lib, step.TargetPath, w.vID, w.slots[i+1], 100)
		copies = append(copies, EpisodeCopy{step.SourceFile, step.TargetPath, id})
	}
	return w.s, w.lib, w.dlID, copies
}

// AlbumUpgradeWorld is PackUpgradeWorld for the tracks of an album.
func AlbumUpgradeWorld(t *testing.T, files ...string) (st *database.Store, dlID int64, copies []EpisodeCopy) {
	t.Helper()
	w := albumSetup(t, 1, files...)
	var vID int64
	if err := w.s.Read().QueryRow("SELECT version_id FROM slots WHERE id = ?", w.slots[0]).Scan(&vID); err != nil {
		t.Fatal(err)
	}
	for i, step := range targets(t, w.s, w.dlID) {
		id, _ := oldAt(t, w.s, w.lib, step.TargetPath, vID, w.slots[i], 100)
		copies = append(copies, EpisodeCopy{step.SourceFile, step.TargetPath, id})
	}
	return w.s, w.dlID, copies
}

// SeasonWorld is a show whose first episode is wanted, for imports by hand.
func SeasonWorld(t *testing.T) (st *database.Store, lib, folder string, slotID int64) {
	t.Helper()
	w := showSetup(t, []int{2})
	return w.s, w.lib, filepath.Join(w.lib, w.folder, "Season 1"), w.slots[1]
}

// MovieWorld is a movie with an empty slot, for imports by hand.
func MovieWorld(t *testing.T) (st *database.Store, slotID int64) {
	t.Helper()
	w := setup(t)
	heldSQL(t, w, "UPDATE slots SET state = 'wanted', active_download_id = NULL")
	return w.s, w.slotID
}

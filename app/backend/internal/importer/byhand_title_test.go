package importer

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

func titleScan(t *testing.T, w showWorld, dir string, of ByHandTitle) map[string]ByHandFile {
	t.Helper()
	im := &Importer{Store: w.s, SavePath: dir}
	sc, err := im.ScanForTitle(context.Background(), dir, of)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]ByHandFile{}
	for _, f := range sc.Files {
		out[f.Name] = f
	}
	return out
}

func onlyTitle(t *testing.T, w showWorld) int64 {
	t.Helper()
	var id int64
	if err := w.s.Read().QueryRow("SELECT id FROM titles LIMIT 1").Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func guessed(f ByHandFile) [2]int {
	if f.Guess.Season == nil || f.Guess.Episode == nil {
		return [2]int{-1, -1}
	}
	return [2]int{*f.Guess.Season, *f.Guess.Episode}
}

// Started from a show, the names are read for their episode only: another
// show's name, or none, does not matter.
func TestScanForShowReadsOnlyTheEpisode(t *testing.T) {
	w := showSetup(t, nil)
	dir := t.TempDir()
	for _, n := range []string{"S01E01.mkv", "Vallee.de.Cuivre.S01E02.1080p.WEB-DL.mkv", "Some.Other.Show.1x03.mkv", "clip.mkv", "S01E09.mkv", "song.mp3",
		"Extras/S01E04.mkv", "Sample/S01E04.mkv", "Trailer.mkv"} {
		write(t, filepath.Join(dir, filepath.FromSlash(n)), 2048)
	}
	id := onlyTitle(t, w)
	got := titleScan(t, w, dir, ByHandTitle{TitleID: id})
	if _, ok := got["song.mp3"]; ok || len(got) != 8 {
		t.Fatalf("a music file is no part of a show: %d files %+v", len(got), got)
	}
	for name, want := range map[string][2]int{"S01E01.mkv": {1, 1}, "Vallee.de.Cuivre.S01E02.1080p.WEB-DL.mkv": {1, 2}, "Some.Other.Show.1x03.mkv": {1, 3},
		"clip.mkv": {-1, -1}, "S01E09.mkv": {-1, -1}} {
		f := got[name]
		if guessed(f) != want || f.Guess.TitleID != id || f.Guess.TitleName != "Copper Valley" || f.Note != "" {
			t.Errorf("%s: %v, want %v (%+v)", name, guessed(f), want, f)
		}
	}
	if f := got["S01E01.mkv"]; f.Guess.SlotID != w.slots[1] || f.Guess.Confidence < MinConfidence {
		t.Errorf("a clear episode number starts ticked: %+v", f.Guess)
	}
	for _, name := range []string{"Extras/S01E04.mkv", "Trailer.mkv"} {
		if got[name].Note != BonusNote {
			t.Errorf("%s is an extra: %+v", name, got[name])
		}
	}
	if got["Sample/S01E04.mkv"].Note == "" {
		t.Errorf("the sample has no note: %+v", got["Sample/S01E04.mkv"])
	}
}

func TestScanForSeasonAndEpisodeKeepsToThem(t *testing.T) {
	w := showSetup(t, nil)
	dir := t.TempDir()
	for _, n := range []int{1, 2} {
		write(t, filepath.Join(dir, ep(n)), 2048)
	}
	id, one, two, three := onlyTitle(t, w), 1, 2, 3
	name := "Thaw"
	if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
		it := &mediafiles.Item{TitleID: id, Kind: "episode", Numbers: mediafiles.Numbers{Season: &two, Episode: &one}, Name: &name, KeepUpToDate: true, SourceIDs: map[string]string{}}
		_, err := database.Insert(tx, "items", it, domain.System)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, f := range titleScan(t, w, dir, ByHandTitle{TitleID: id, Season: &two}) {
		if guessed(f) != [2]int{-1, -1} || f.Guess.TitleID != id || f.Guess.SlotID != 0 {
			t.Errorf("season 2 took a file of season 1: %+v", f)
		}
	}
	got := titleScan(t, w, dir, ByHandTitle{TitleID: id, Season: &one, Episode: &two})
	if guessed(got[ep(1)]) != [2]int{-1, -1} || guessed(got[ep(2)]) != [2]int{1, 2} {
		t.Fatalf("episode 2 only: %+v", got)
	}

	// The one video picked for an episode is that episode when its name gives
	// no number, never when it gives another one.
	lone := t.TempDir()
	write(t, filepath.Join(lone, "holiday.mkv"), 2048)
	write(t, filepath.Join(lone, "Sample", "holiday.mkv"), 10)
	f := titleScan(t, w, lone, ByHandTitle{TitleID: id, Season: &one, Episode: &three})["holiday.mkv"]
	if guessed(f) != [2]int{1, 3} || f.Guess.SlotID != w.slots[3] || f.Guess.Confidence != MinConfidence {
		t.Fatalf("the lone video: %+v", f.Guess)
	}
	other := t.TempDir()
	write(t, filepath.Join(other, ep(1)), 2048)
	if f := titleScan(t, w, other, ByHandTitle{TitleID: id, Season: &one, Episode: &three})[ep(1)]; guessed(f) != [2]int{-1, -1} {
		t.Fatalf("a file that says episode 1 was taken for episode 3: %+v", f.Guess)
	}
	write(t, filepath.Join(lone, "beach.mkv"), 2048)
	for name, f := range titleScan(t, w, lone, ByHandTitle{TitleID: id, Season: &one, Episode: &three}) {
		if guessed(f) != [2]int{-1, -1} {
			t.Errorf("two videos with no number, and %s was guessed: %+v", name, f.Guess)
		}
	}
}

// A show whose seasons the old app numbers differently gets no episode read
// from a name here either.
func TestScanForShowWithOtherSeasonNumbers(t *testing.T) {
	w := showSetup(t, nil)
	if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE titles SET seasons_differ = 1")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, ep(1)), 2048)
	id, one, two := onlyTitle(t, w), 1, 2
	for _, of := range []ByHandTitle{{TitleID: id}, {TitleID: id, Season: &one, Episode: &two}} {
		if f := titleScan(t, w, dir, of)[ep(1)]; guessed(f) != [2]int{-1, -1} || f.Guess.TitleID != id {
			t.Fatalf("%+v guessed %+v", of, f.Guess)
		}
	}
}

func TestScanForTitleRefusals(t *testing.T) {
	w := showSetup(t, nil)
	im := &Importer{Store: w.s, SavePath: w.dl}
	id, one, nine := onlyTitle(t, w), 1, 9
	for name, of := range map[string]ByHandTitle{
		"no such title":           {TitleID: id + 50},
		"an episode, no season":   {TitleID: id, Episode: &one},
		"a season it lacks":       {TitleID: id, Season: &nine},
		"an episode it lacks":     {TitleID: id, Season: &one, Episode: &nine},
		"a season without a show": {Season: &one},
	} {
		if _, err := im.ScanForTitle(context.Background(), w.dl, of); !errors.Is(err, ErrByHandTitle) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := im.ScanForTitle(context.Background(), t.TempDir(), ByHandTitle{TitleID: id}); !refusedPlace(t, err) {
		t.Errorf("a folder outside the import places: %v", err)
	}
}

// addSeason gives the show a second season of four episodes.
func addSeason(t *testing.T, w showWorld, id int64) {
	t.Helper()
	two, name := 2, "Thaw"
	if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
		for n := 1; n <= 4; n++ {
			it := &mediafiles.Item{TitleID: id, Kind: "episode", Numbers: mediafiles.Numbers{Season: &two, Episode: &n}, Name: &name, KeepUpToDate: true, SourceIDs: map[string]string{}}
			if _, err := database.Insert(tx, "items", it, domain.System); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// A lone file whose name still holds a number may be another episode, so
// whoever picked it is asked.
func TestScanForEpisodeLeavesANumberAlone(t *testing.T) {
	w := showSetup(t, nil)
	id, one, three := onlyTitle(t, w), 1, 3
	for name, want := range map[string][2]int{
		"Episode 2.mkv": {-1, -1}, "E02.mkv": {-1, -1}, "02.mkv": {-1, -1}, "102.mkv": {-1, -1}, "Copper.Valley.102.720p.mkv": {-1, -1}, "Copper Valley Folge 2.mkv": {-1, -1},
		"Copper.Valley.2019.1080p.WEB-DL.DDP5.1.x264.mkv": {1, 3}, "holiday_10bit_4K.mkv": {1, 3},
	} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, name), 2048)
		if f := titleScan(t, w, dir, ByHandTitle{TitleID: id, Season: &one, Episode: &three})[name]; guessed(f) != want {
			t.Errorf("%s: %v, want %v", name, guessed(f), want)
		}
	}
}

// "Episode 3" reads as season 1, which the folder it lies in can contradict.
func TestScanForShowReadsTheSeasonFolder(t *testing.T) {
	w := showSetup(t, nil)
	id := onlyTitle(t, w)
	addSeason(t, w, id)
	dir := filepath.Join(t.TempDir(), "Copper Valley")
	want := map[string][2]int{"Season 2/Copper Valley Episode 3.mkv": {-1, -1}, "Specials/Copper Valley Episode 3.mkv": {-1, -1}, "Season 1/Copper Valley Episode 3.mkv": {1, 3},
		"Copper Valley Episode 2.mkv": {1, 2}, "Season 1/Copper Valley S02E03.mkv": {2, 3}, "Season 1/2x04.mkv": {2, 4}}
	for n := range want {
		write(t, filepath.Join(dir, filepath.FromSlash(n)), 2048)
	}
	for name, f := range titleScan(t, w, dir, ByHandTitle{TitleID: id}) {
		if guessed(f) != want[name] {
			t.Errorf("%s: %v, want %v", name, guessed(f), want[name])
		}
	}
}

func TestScanForAnotherVersion(t *testing.T) {
	w := showSetup(t, nil)
	id := onlyTitle(t, w)
	var second, slot int64
	if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
		var v mediafiles.Version
		if err := database.Get(context.Background(), tx, "versions", w.vID, &v); err != nil {
			return err
		}
		v.ID, v.IsMain, v.Label = 0, false, "Second"
		var err error
		if second, err = database.Insert(tx, "versions", &v, domain.System); err != nil {
			return err
		}
		var item int64
		if err := tx.QueryRow("SELECT item_id FROM slots WHERE id = ?", w.slots[1]).Scan(&item); err != nil {
			return err
		}
		slot, err = database.Insert(tx, "slots", &mediafiles.Slot{ItemID: item, VersionID: second, State: "wanted"}, domain.System)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, ep(1)), 2048)
	if f := titleScan(t, w, dir, ByHandTitle{TitleID: id, VersionID: second})[ep(1)]; f.Guess.VersionID != second || f.Guess.SlotID != slot {
		t.Fatalf("the second Version: %+v", f.Guess)
	}
	if f := titleScan(t, w, dir, ByHandTitle{TitleID: id})[ep(1)]; f.Guess.VersionID != w.vID || f.Guess.SlotID != w.slots[1] {
		t.Fatalf("the main Version: %+v", f.Guess)
	}
	im := &Importer{Store: w.s, SavePath: dir}
	if _, err := im.ScanForTitle(context.Background(), dir, ByHandTitle{TitleID: id, VersionID: second + 9}); !errors.Is(err, ErrByHandTitle) {
		t.Fatalf("a Version it lacks: %v", err)
	}
}

// A show called like an extras folder is not made of extras.
func TestScanForShowNamedExtras(t *testing.T) {
	w := showSetup(t, nil)
	if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE titles SET name = 'Extras'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, "Extras", "Season 1", "Extras.S01E01.mkv"), 2048)
	if f := titleScan(t, w, dir, ByHandTitle{TitleID: onlyTitle(t, w)})["Extras/Season 1/Extras.S01E01.mkv"]; guessed(f) != [2]int{1, 1} || f.Note != "" {
		t.Fatalf("%+v", f)
	}
}

// Bonus videos are judged as in every other scan, and never among the specials,
// where they belong.
func TestScanForShowNotesBonusVideos(t *testing.T) {
	w := showSetup(t, nil)
	id, zero, one, five := onlyTitle(t, w), 0, 1, 5
	if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
		name := "On the Set"
		it := &mediafiles.Item{TitleID: id, Kind: "episode", Numbers: mediafiles.Numbers{Season: &zero, Episode: &five}, Name: &name, KeepUpToDate: true, SourceIDs: map[string]string{}}
		_, err := database.Insert(tx, "items", it, domain.System)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, n := range []string{"Copper.Valley.S01E01.mkv", "Copper.Valley.S01E02.Trailer.mkv", "Extras/Copper.Valley.S01E03.mkv", "Extras/Copper.Valley.S00E05.mkv", "Copper.Valley.S00E05.Interview.mkv"} {
		write(t, filepath.Join(dir, filepath.FromSlash(n)), 2048)
	}
	for name, f := range titleScan(t, w, dir, ByHandTitle{TitleID: id}) {
		want := ""
		if name == "Copper.Valley.S01E02.Trailer.mkv" || name == "Extras/Copper.Valley.S01E03.mkv" {
			want = BonusNote
		}
		if f.Note != want || guessed(f) == [2]int{-1, -1} {
			t.Errorf("%s: note %q, want %q (%v)", name, f.Note, want, guessed(f))
		}
	}
	lone := t.TempDir()
	write(t, filepath.Join(lone, "interview.mkv"), 2048)
	if f := titleScan(t, w, lone, ByHandTitle{TitleID: id, Season: &zero, Episode: &five})["interview.mkv"]; f.Note != "" || guessed(f) != [2]int{0, 5} {
		t.Errorf("the lone video picked for a special: %+v", f)
	}
	if f := titleScan(t, w, lone, ByHandTitle{TitleID: id, Season: &one, Episode: &one})["interview.mkv"]; f.Note != BonusNote || guessed(f) != [2]int{-1, -1} {
		t.Errorf("a lone bonus video is no episode: %+v", f)
	}
}

// Started from a movie, every video is that movie whatever its name says.
func TestScanForMovieTakesAnyName(t *testing.T) {
	w := setup(t)
	dir := t.TempDir()
	for _, n := range []string{"dp2.mkv", "Other.Movie.1999.1080p.BluRay.mkv", "Featurettes/dune.mkv", "dune-trailer.mkv", "sample.mkv", "theme.flac",
		"Dune.Part.Two.2024.mkv", "Dune - Part Two.mkv", "Other.Movie.1999.mkv", "Some.Show.S01E01.mkv"} {
		write(t, filepath.Join(dir, filepath.FromSlash(n)), 2048)
	}
	var id int64
	if err := w.s.Read().QueryRow("SELECT id FROM titles WHERE kind = 'movie' LIMIT 1").Scan(&id); err != nil {
		t.Fatal(err)
	}
	im := &Importer{Store: w.s, SavePath: dir}
	sc, err := im.ScanForTitle(context.Background(), dir, ByHandTitle{TitleID: id})
	if err != nil || len(sc.Files) != 9 {
		t.Fatalf("scan %v %+v", err, sc.Files)
	}
	for _, f := range sc.Files {
		if f.Guess.TitleID != id || f.Guess.SlotID != w.slotID || f.Guess.Season != nil {
			t.Errorf("%s: %+v", f.Name, f.Guess)
		}
		if want := map[string]float64{"dp2.mkv": MinConfidence, "Other.Movie.1999.1080p.BluRay.mkv": MinConfidence - 0.2, "Dune.Part.Two.2024.mkv": 1, "Dune - Part Two.mkv": 1, "Other.Movie.1999.mkv": MinConfidence - 0.2, "Some.Show.S01E01.mkv": MinConfidence - 0.2}[f.Name]; want != 0 && f.Guess.Confidence != want {
			t.Errorf("%s: confidence %v, want %v", f.Name, f.Guess.Confidence, want)
		}
		if extra := slices.Contains([]string{"Featurettes/dune.mkv", "dune-trailer.mkv", "sample.mkv"}, f.Name); extra == (f.Note == "") {
			t.Errorf("%s: note %q", f.Name, f.Note)
		}
	}
	one := 1
	if _, err := im.ScanForTitle(context.Background(), dir, ByHandTitle{TitleID: id, Season: &one}); !errors.Is(err, ErrByHandTitle) {
		t.Errorf("a season of a movie: %v", err)
	}
	// A word of the title's own name marks no extra.
	if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE titles SET name = 'The Interview' WHERE id = ?", id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	own := t.TempDir()
	write(t, filepath.Join(own, "The.Interview.2014.mkv"), 2048)
	im.SavePath = own
	if sc, err := im.ScanForTitle(context.Background(), own, ByHandTitle{TitleID: id}); err != nil || len(sc.Files) != 1 || sc.Files[0].Note != "" {
		t.Errorf("the movie's own name: %v %+v", err, sc.Files)
	}
}

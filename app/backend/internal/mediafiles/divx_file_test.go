package mediafiles

import (
	"os"
	"path/filepath"
	"testing"
)

// A ".divx" trailer put beside the title by hand counts.
func TestDivxTrailerPutByHand(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(dir, "Heat (1995)-trailer.divx")
	if err := os.WriteFile(own, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findTrailer(trailerTitle{Folder: dir, Video: filepath.Join(dir, "Heat (1995).mkv")}); got != own {
		t.Errorf("trailer %q", got)
	}
}

// A release turned down, or the one a copy came from, is still that release
// when it is listed as a ".divx" file.
func TestDivxNameIsTheSameRelease(t *testing.T) {
	const name = "Harbor.Lights.S01E01.DVDRip.XviD-GRP"
	for _, c := range [][2]string{
		{name, name + ".divx"}, {name, name + ".DIVX"}, {name + ".avi", name + ".divx"},
		// Equal before ".divx" was a file ending, and still equal.
		{"Copper.Valley.DVDRip.DivX", "Copper.Valley.DVDRip.DivX.avi"}, {"Copper Valley DVDRip DivX", "copper.valley.dvdrip.divx"}, {"DivX", "divx"},
	} {
		if !sameRelease(c[0], c[1]) || turnedDownKey(c[0]) != turnedDownKey(c[1]) {
			t.Errorf("%q and %q differ", c[0], c[1])
		}
	}
	if other := "Harbor.Lights.S01E01.DVDRip.XviD-OTHER.divx"; sameRelease(name, other) || turnedDownKey(name) == turnedDownKey(other) {
		t.Errorf("%q and %q are one", name, other)
	}
}

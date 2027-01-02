package library

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
	"github.com/HolyArrs/holyarrs/app/backend/internal/metadata"
)

// A folder whose only video ends in .divx is found by the Library scan.
func TestPlanAdoptDivxFile(t *testing.T) {
	s := open(t)
	lf := addFolder(t, s)
	md := &metadata.Static{Movies: []metadata.Movie{tagMovie("949", "Heat", 1995, "tt0113277"), tagMovie("348", "Alien", 1979, "")}}
	writeFile(t, filepath.Join(lf.Path, "Heat (1995)", "Heat (1995).divx"), "h")
	writeFile(t, filepath.Join(lf.Path, "Alien (1979)", "ALIEN.DIVX"), "a")
	p, err := PlanAdopt(context.Background(), s.Read(), md, lf.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := byFolder(p)
	for folder, want := range map[string]string{"Heat (1995)": "Heat (1995).divx", "Alien (1979)": "ALIEN.DIVX"} {
		if c := got[folder]; c.Status != "matched" || c.Main != folder+"/"+want {
			t.Errorf("%s: %+v", folder, c)
		}
	}
}

// On an old install a ".divx" beside the copy in use is listed as a leftover:
// the copy stays linked and both files stay on disk.
func TestDivxBesideACopyInUseStaysALeftover(t *testing.T) {
	svc, s, id, rel := movieWithFoundCopy(t, "")
	ctx := context.Background()
	var lf mediafiles.LibraryFolder
	if err := database.Get(ctx, s.Read(), "library_folders", versionsOf(t, s, id)[0].LibraryFolderID, &lf); err != nil {
		t.Fatal(err)
	}
	rescan := func() {
		if _, err := svc.Rescan(ctx, domain.System); err != nil {
			t.Fatal(err)
		}
	}
	rescan()
	used := slotsOf(t, s, id)[0].FileID
	if used == nil {
		t.Fatal("no copy in use")
	}
	other := filepath.ToSlash(filepath.Join(filepath.Dir(rel), "Dune.Part.Two.2024.DVDRip.divx"))
	writeFile(t, filepath.Join(lf.Path, filepath.FromSlash(other)), "second copy")
	rescan()
	ls, err := svc.Leftovers(ctx, id)
	if err != nil || len(ls) != 1 || ls[0].RelativePath != other {
		t.Fatalf("leftovers %+v %v", ls, err)
	}
	if now := slotsOf(t, s, id)[0].FileID; now == nil || *now != *used {
		t.Fatalf("copy in use %v, was %d", now, *used)
	}
	for _, f := range []string{rel, other} {
		if _, err := os.Stat(filepath.Join(lf.Path, filepath.FromSlash(f))); err != nil {
			t.Error(err)
		}
	}
}

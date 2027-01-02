package importer

import (
	"path"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/releasename"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// An import by a chosen TMDB episode order names the file as a rename does.
func TestEpisodeOrderImportLanguage(t *testing.T) {
	namer := mediafiles.EpisodeNamer
	t.Cleanup(func() { mediafiles.EpisodeNamer = namer })
	mediafiles.EpisodeNamer = func(_ string, season int, _ string) map[int]string {
		return map[int]map[int]string{1: {5: "Cinq"}, 2: {1: "Faux"}}[season]
	}
	ns := mediafiles.NamingDefaults()
	ns.TitleLanguage = "fr"
	target := ShowTarget{LibraryPath: t.TempDir(), FolderName: "Office", Show: mediafiles.TitleRef{Name: "Office", Kind: "show"},
		IDs: map[string]string{"tmdb": "1"}, DetailsSource: "tmdb", Order: mediafiles.OrderAired, ByOrder: true, Naming: &ns}
	eps := []Episode{{Ref: mediafiles.EpisodeRef{Season: 1, Episode: 5, AltSeason: 2, AltEpisode: 1}, Name: "Chapter 5"}}
	got := path.Base(target.episodePath(releasename.Result{}, "a.mkv", eps))
	if got != "Office - S02E01 - Cinq.mkv" {
		t.Fatalf("name %q", got)
	}
}

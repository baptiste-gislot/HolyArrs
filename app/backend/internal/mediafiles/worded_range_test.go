package mediafiles

import (
	"strings"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/releasename"
)

// An episode range after words about the language or the quality is the
// show's episodes, not a movie.
func TestWordedRange(t *testing.T) {
	lib := []TitleRef{
		{ID: 1, Name: "Ranma ½", Year: 1989, Kind: "show", Aliases: []string{"Ranma 1/2"}},
		{ID: 2, Name: "Copper Valley", Aliases: []string{"Kupfertal"}, Kind: "show"},
		{ID: 3, Name: "Harbor", Kind: "show"}, {ID: 4, Name: "Harbor", Year: 1999, Kind: "movie"},
	}
	for _, c := range []struct {
		name  string
		first int
		last  int // 0: left as it was
	}{
		{"Ranma 1/2 - Español Latino DUB 01-161 [720p][x264][BDRip][Dual Audio]", 1, 161},
		{"Ranma 1/2 01-161 [720p]", 1, 161},
		{"Ranma 1/2 (1989) Español Latino DUB 01-161 [720p]", 1, 161},
		{"[Grp] Ranma 1/2 Español Latino DUB 01-161 [720p]", 1, 161},
		{"Copper.Valley.GERMAN.DUB.001-026.1080p.WEB.x264-GRP", 1, 26},
		{"Copper Valley Castellano 013 ~ 024 [BD 1080p] [Batch]", 13, 24},
		{"Copper Valley DUB 00-08 [720p]", 0, 8},
		{"Copper Valley Kupfertal DUB 01-12 [720p]", 1, 12},
		{"Copper Valley BD 01-12 [1080p]", 1, 12},
		{"[Grp] Copper Valley DVD 01-26 [480p]", 1, 26},
		{"Copper Valley 01-12 Complete 1080p WEB-DL", 1, 12},
		{"Copper Valley DUB 01-08 [BD 1080p]", 1, 8},
		// Left as they were.
		{"Copper Valley Movies 01-12 [720p]", 0, 0},
		{"Copper Valley OVA 01-12 [720p]", 0, 0},
		{"Copper Valley Season 2 01-12 [720p]", 0, 0},
		{"Copper Valley DUB 01-12 Specials [720p]", 0, 0},
		{"Copper Valley Returns 01-12 [720p]", 0, 0},
		{"The Copper Valley Heist 01-12 [720p]", 0, 0},
		{"Copper Valley DUB 1-12 [720p]", 0, 0},
		{"[1080p] Copper Valley DUB 01-12 [x265]", 0, 0}, // a tag in front is no group
		{"Copper Valley DUB 09-10 [720p]", 0, 0},
		{"Copper Valley DUB 07-27 [720p]", 0, 0},
		{"Copper Valley BD 01-03 [1080p]", 0, 0},
		{"Copper Valley [BD] 01-03 [1080p]", 0, 0},
		{"Copper_Valley_BD_01-03_[1080p]", 0, 0},
		{"Copper Valley BDRip 01-03 [1080p]", 0, 0},
		{"Copper Valley BluRay 01-03 [1080p]", 0, 0},
		{"Copper Valley Blu-ray 01-03 [1080p]", 0, 0},
		{"Copper Valley DVD 01-03 [480p]", 0, 0},
		{"Copper Valley DVD9 01-03 [480p]", 0, 0},
		{"Copper Valley DVDRip 01-03 [480p]", 0, 0},
		{"Copper Valley 01-08 Complete 1080p WEB-DL", 0, 0},
		{"Copper Valley Complete 01-08 1080p WEB-DL", 0, 0},
		{"Ranma 1/2 (2024) DUB 01-12 [720p]", 0, 0},
		{"Copper Valley DUB 05-18 [720p]", 0, 0},
		{"Copper Valley DUB 012-010 [720p]", 0, 0},
		{"Copper Valley DUB 1999-2003 [720p]", 0, 0},
		{"Copper Valley (2019) DUB 01-12 [720p]", 0, 0},
		{"Copper Valley DUB 01-12 [FLAC]", 0, 0},
		{"Copper Valley DUB 01-12 [720p].mkv", 0, 0},
		{"Harbor DUB 01-12 [720p]", 0, 0},
		{"Nothing Here DUB 01-12 [720p]", 0, 0},
		{"Copper Valley 009 - 12 [720p]", 0, 0},
		{"Copper Valley Copper Valley 01-12 [720p]", 0, 0},
	} {
		h := releasename.Hints{Show: true}
		p := ParseForLibrary(c.name, h, lib)
		if c.last == 0 {
			if plain := releasename.Parse(c.name, h); p.Kind.Value != plain.Kind.Value || p.Title.Value != plain.Title.Value {
				t.Errorf("%s: read as %s %q, want it left", c.name, p.Kind.Value, p.Title.Value)
			}
			continue
		}
		if p.Kind.Value != releasename.KindAbsolute || p.Show == nil || len(p.Show.Absolute) != c.last-c.first+1 || p.Show.Absolute[0] != c.first ||
			p.Original != c.name || p.Resolution.Value == 0 || MatchRelease(p, lib).Title == nil {
			t.Errorf("%s: read as %s %q %+v", c.name, p.Kind.Value, p.Title.Value, p.Show)
		}
	}
	// The run's end is no release group.
	if p := ParseForLibrary("Copper Valley DUB 01-12 1080p WEB", releasename.Hints{Show: true}, lib); p.Show == nil || p.Group.Value != "" {
		t.Errorf("group %q", p.Group.Value)
	}
	daily := ParseForLibrary("Copper Valley 01-15 [720p]", releasename.Hints{Show: true}, lib)
	eps := []EpisodeRef{{ItemID: 1, Season: 1, Episode: 1, Absolute: 1}}
	if found, why := MatchEpisodes(daily, OrderDaily, eps); len(found) != 0 || !strings.Contains(why, "daily") {
		t.Errorf("daily: %v %q", found, why)
	}
	p := ParseForLibrary("Ranma 1/2 - Español Latino DUB 01-161 [720p][x264][BDRip][Dual Audio]", releasename.Hints{Show: true}, lib)
	if len(p.Languages) != 1 || p.Languages[0] != "es" || p.Codec.Value == "" || p.Source.Value == "" {
		t.Errorf("tags lost: %v %q %q", p.Languages, p.Codec.Value, p.Source.Value)
	}
}

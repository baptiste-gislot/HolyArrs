package library

import (
	"slices"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/importer"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// A rename names an episode file by where the show's details come from.
func TestEpisodeFactsCarryDetailsSource(t *testing.T) {
	eps := []importer.Episode{{Ref: mediafiles.EpisodeRef{Season: 6, Episode: 6, AirDay: "2009-10-15"}, Name: "Mafia"}}
	got := episodeFacts(mediafiles.Title{Name: "Office", MetadataSource: "tvdb"}, mediafiles.File{RelativePath: "a.mkv"}, eps)
	if got.DetailsSource != "tvdb" || !slices.Equal(got.AirDays, []string{"2009-10-15"}) {
		t.Fatalf("facts %q %v", got.DetailsSource, got.AirDays)
	}
}

// A show following a chosen TMDB episode order numbers its files apart from
// TMDB's aired seasons, so a rename takes the translated name by TMDB's own numbers.
func TestEpisodeOrderRenameLanguage(t *testing.T) {
	namer := mediafiles.EpisodeNamer
	t.Cleanup(func() { mediafiles.EpisodeNamer = namer })
	mediafiles.EpisodeNamer = func(_ string, season int, _ string) map[int]string {
		return map[int]map[int]string{1: {5: "Cinq"}, 2: {1: "Faux"}}[season]
	}
	group := "0123456789abcdef01234567"
	title := mediafiles.Title{Name: "Office", MetadataSource: "tmdb", SourceIDs: map[string]string{"tmdb": "1"}, EpisodeGroupID: &group}
	eps := []importer.Episode{{Ref: mediafiles.EpisodeRef{Season: 1, Episode: 5, AltSeason: 2, AltEpisode: 1, AirDay: "2009-10-15"}, Name: "Five"}}
	ns := mediafiles.NamingDefaults()
	ns.TitleLanguage = "fr"
	got := mediafiles.EpisodeFile(ns, episodeFacts(title, mediafiles.File{RelativePath: "a.mkv"}, eps))
	if got != "Office - S02E01 - Cinq.mkv" {
		t.Fatalf("name %q", got)
	}
}

package mediafiles

import (
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/releasename"
)

// A number in front stays part of the name when no episode answers the rest:
// neither the number nor the episode exists, so there is nothing to agree.
func TestParseForShowKeepsNumberWithNoEpisode(t *testing.T) {
	eps := []EpisodeRef{{ItemID: 1, Season: 21, Episode: 100, Absolute: 991}}
	p := ParseForShow("9999 One Piece S22E05.mkv", releasename.Hints{}, TitleRef{Name: "One Piece"}, nil, OrderAired, eps, NumberingUnsure)
	if p.Title.Value != "9999 One Piece" {
		t.Fatalf("title %q", p.Title.Value)
	}
}

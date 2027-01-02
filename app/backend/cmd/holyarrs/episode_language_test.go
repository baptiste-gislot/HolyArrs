package main

import (
	"slices"
	"sync/atomic"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
	"github.com/HolyArrs/holyarrs/app/backend/internal/metadata"
)

// File names read a season's air days and both names through the app's TMDB.
// Not parallel: the app sets the reader for the whole process.
func TestEpisodeDaterReadsTMDB(t *testing.T) {
	var hits atomic.Int32
	discoverRig(t, languageTMDB(t, &hits))
	got := mediafiles.EpisodeDater("21", 1, "es")
	want := []metadata.SeasonName{{AirDay: "2024-01-01", English: "Pilot", Name: "Piloto", Number: 1}, {AirDay: "2024-01-08", English: "Two", Number: 2}}
	if !slices.Equal(got, want) {
		t.Fatalf("season %+v, want %+v", got, want)
	}
}

package importer

import (
	"fmt"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

func TestPlanTracksAlbumNamedLikeATrack(t *testing.T) {
	discs := [][]string{
		{"In Your Honor", "No Way Back", "Best of You", "DOA", "Hell", "The Last Song", "Free Me", "Resolve", "The Deepest Blues Are Black", "End Over End"},
		{"Still", "What If I Do", "Miracle", "Another Round", "Friend of a Friend", "Over and Out", "On the Mend", "Virginia Moon", "Cold Day in the Sun", "Razor"},
	}
	at := AlbumTarget{LibraryPath: "/lib", ArtistFolder: "Foo Fighters", Artist: "Foo Fighters", Album: "In Your Honor"}
	var cands []Candidate
	want := map[string]int64{}
	for d, names := range discs {
		for i, name := range names {
			id := int64(100*(d+1) + i + 1)
			at.Tracks = append(at.Tracks, Track{ItemID: id, Disc: d + 1, Number: i + 1, Name: name, SlotID: id, Wanted: true})
			p := fmt.Sprintf("/dl/In Your Honor (2005)/Copy Control CD %02d/Foo Fighters - In Your Honor - %02d - %s.flac", d+1, i+1, name)
			cands = append(cands, Candidate{Path: p, Size: 10})
			want[p] = id
		}
	}
	for _, s := range PlanTracks(cands, at) {
		if s.Method != "hardlink" || s.TargetSlotIDs[0] != want[s.SourceFile] {
			t.Errorf("%s: %s %v %v", s.SourceFile, s.Method, s.TargetSlotIDs, s.Why)
		}
	}
}

func TestPlanTracksAlbumNameBeforeTheTitle(t *testing.T) {
	at := AlbumTarget{LibraryPath: "/lib", ArtistFolder: "A", Artist: "Lab Band", Album: "Harbor Lights", Tracks: []Track{
		{ItemID: 1, Disc: 1, Number: 1, Name: "Harbor Lights", SlotID: 1, Wanted: true},
		{ItemID: 2, Disc: 1, Number: 2, Name: "Love", SlotID: 2, Wanted: true},
		{ItemID: 3, Disc: 2, Number: 1, Name: "Love Song", SlotID: 3, Wanted: true},
		{ItemID: 4, Disc: 2, Number: 2, Name: "Harbor Lights (Reprise)", SlotID: 4, Wanted: true},
	}}
	for _, c := range []struct {
		file string
		slot int64 // 0: left alone
	}{
		{"Lab Band - Harbor Lights.flac", 1},
		{"01 Harbor Lights.flac", 1},
		{"Lab Band - Harbor Lights - 01 - Harbor Lights.flac", 1},
		{"Lab Band - Harbor Lights - 02 - Love.flac", 2},
		{"Lab Band - Harbor Lights - 07 - Love Song.flac", 3},
		{"Lab Band - Harbor Lights - 07 - Harbor Lights (Reprise).flac", 4},
		{"3 Lab Men - Harbor Lights - 07 - Love Song.flac", 3},
		{"Lab Band - Harbor Lights - 11 - Unlisted Demo.flac", 0},
		{"Lab Band - Harbor Lights - 1-10 - Love.flac", 2},
		{"Lab Band - Harbor Lights - Love Song.flac", 3},
		{"01 - Lab Band - Harbor Lights - Love.flac", 2},
	} {
		s := PlanTracks([]Candidate{{Path: "/dl/" + c.file, Size: 1}}, at)[0]
		var got int64
		if s.Method == "hardlink" {
			got = s.TargetSlotIDs[0]
		}
		if got != c.slot {
			t.Errorf("%s: slot %d, want %d (%v)", c.file, got, c.slot, s.Why)
		}
	}
}

func TestPlanTracksAlbumNameEdges(t *testing.T) {
	two := func(a, b string) []Track {
		return []Track{{ItemID: 1, Disc: 1, Number: 1, Name: a, SlotID: 1, Wanted: true},
			{ItemID: 2, Disc: 1, Number: 2, Name: b, SlotID: 2, Wanted: true}}
	}
	discs := func(a, b string) []Track {
		ts := two(a, b)
		ts[1].Disc, ts[1].Number = 2, 1
		return ts
	}
	for _, c := range []struct {
		artist, album, file string
		tracks              []Track
		slot                int64 // 0: left alone
	}{
		{"Lab Band", "Harbor Lights", "03 - Suite - 1. Love.flac", discs("Suite - 1. Love", "Love"), 1},
		{"Lab Band", "Harbor Lights", "Lab Band - Harbor Lights - 02 - Unlisted Demo.flac", two("Harbor Lights", "Open Water"), 0},
		{"Love", "Harbor Lights", "Harbor Lights - Love.flac", two("Harbor Lights", "Love"), 1},
		{"Love", "Harbor Lights", "Love - Harbor Lights.flac", two("Harbor Lights", "Love"), 1},
		{"Lab Band", "Salt & Sea", "Lab Band - Salt & Sea - 11 - Unlisted Demo.flac", discs("Salt and Sea", "Tide"), 0},
		{"Lovebirds", "Signals", "Night Train - 03 - Lovebirds.flac", discs("Night Train", "Love"), 1},
		{"Lab Band", "Harbor Lights", "Harbor Lights - 01 - Lab Band.flac", discs("Harbor Lights", "Love"), 1},
		{"Love", "Harbor Lights", "Love - Harbor Lights - 02 - Love.flac", discs("Harbor Lights", "Love"), 2},
		// The album or the artist last, after a title that holds neither.
		{"Lab Band", "Signals", "Love Me Tomorrow - 02 - Signals.flac", two("Signals", "Love Me Tomorrow"), 2},
		{"Lab Band", "Signals", "Love Me Tomorrow - 02 - Signals (Remastered).flac", discs("Signals", "Love Me Tomorrow"), 2},
		{"Lovebirds", "Signals", "Night Train - 03 - Lovebirds feat. Ann.flac", discs("Night Train", "Love"), 1},
		{"Lovebirds", "Night Train", "Night Train - 03 - Lovebirds feat. Ann.flac", two("Night Train", "Love"), 1},
		{"Love", "Love", "Love - The Wizard - 02 - Love.flac", two("Love", "The Wizard"), 2},
		{"Love", "Signals", "Love Me Tomorrow - 02 - Love.flac", discs("Signals", "Love Me Tomorrow"), 2},
		{"Love", "Battery Acid", "Love - Battery Acid - 02 - Love Me.flac", discs("Battery", "Love Me"), 2},
		{"Lab Band", "Signals", "Lab Band - Signals (Deluxe Edition) - 02 Love.flac", two("Signals", "Love"), 2},
		{"Lab Band", "Signals", "Lab Band - Signals [Deluxe] - 02 - Love.flac", two("Signals", "Love"), 2},
		{"Lab Band", "Signals (Remastered)", "Lab Band - Signals (Remastered) - 02 Love.flac", two("Signals (Remastered)", "Love"), 2},
		// A name before the number that is not the album's.
		{"Love Battery", "Dayglo", "Love Battery - Dayglo - 02 - Hell.flac", discs("Battery", "Hell"), 2},
		// Albums named after the artist, and titles that start with a digit.
		{"Black Sabbath", "Black Sabbath", "Black Sabbath - Black Sabbath - 02 The Wizard.flac", two("Black Sabbath", "The Wizard"), 2},
		{"Iron Maiden", "Iron Maiden", "Iron Maiden - Iron Maiden (1980) - 02 Prowler.flac", two("Iron Maiden", "Prowler"), 2},
		{"Van Halen", "1984", "1984 - Van Halen - 1984 - 02 Jump.flac", two("1984", "Jump"), 2},
		{"Lab Band", "Harbor Lights", "lab_band-harbor_lights-03-99_nights.flac", two("Harbor Lights", "99 Nights"), 2},
	} {
		at := AlbumTarget{LibraryPath: "/lib", ArtistFolder: "A", Artist: c.artist, Album: c.album, Tracks: c.tracks}
		s := PlanTracks([]Candidate{{Path: "/dl/" + c.file, Size: 1}}, at)[0]
		var got int64
		if s.Method == "hardlink" {
			got = s.TargetSlotIDs[0]
		}
		if got != c.slot {
			t.Errorf("%s: slot %d, want %d (%v)", c.file, got, c.slot, s.Why)
		}
	}
}

func TestByFileNameKnowsTheArtist(t *testing.T) {
	al := &musicAlbum{part: mediafiles.Part{Name: "Harbor Lights"}, artist: "Love", tracks: []musicTrack{
		{disc: 1, number: 1, name: "Harbor Lights", slot: 1},
		{disc: 1, number: 2, name: "Love", slot: 2},
	}}
	tr, ok := al.byFileName(&ByHandFile{Path: "/dl/Harbor Lights - Love.flac", Size: 1})
	if !ok || tr.name != "Harbor Lights" {
		t.Fatalf("%v %+v", ok, tr)
	}
}

// The album and the number may stand any way before the title.
func TestPlanTracksAlbumNumberTitleForms(t *testing.T) {
	at := AlbumTarget{LibraryPath: "/lib", ArtistFolder: "A", Artist: "Lab Band", Album: "Harbor Lights", Tracks: []Track{
		{ItemID: 1, Disc: 1, Number: 1, Name: "Harbor Lights", SlotID: 1, Wanted: true},
		{ItemID: 2, Disc: 1, Number: 2, Name: "Love", SlotID: 2, Wanted: true},
		{ItemID: 3, Disc: 2, Number: 1, Name: "Love Song", SlotID: 3, Wanted: true},
	}}
	for _, c := range []struct {
		file string
		slot int64
	}{
		{"Lab Band - Harbor Lights - 07 Love Song", 3},
		{"Lab_Band_-_Harbor_Lights_-_07_-_Love_Song", 3},
		{"lab_band-harbor_lights-07-love_song", 3},
		{"Harbor Lights 07 Love Song", 3},
		{"Lab Band - Harbor Lights (2005) - 07 Love Song (Remastered)", 3},
		{"Lab_Band_-_Harbor_Lights_-_01_-_Harbor_Lights", 1},
		// A year or more words after the album name are no track number.
		{"Lab Band - Harbor Lights (2011 Love Remaster)", 1},
		{"Lab Band - Harbor Lights (24 Bit Love Mix)", 1},
	} {
		s := PlanTracks([]Candidate{{Path: "/dl/" + c.file + ".flac", Size: 1}}, at)[0]
		var got int64
		if s.Method == "hardlink" {
			got = s.TargetSlotIDs[0]
		}
		if got != c.slot {
			t.Errorf("%s: slot %d, want %d (%v)", c.file, got, c.slot, s.Why)
		}
	}
}

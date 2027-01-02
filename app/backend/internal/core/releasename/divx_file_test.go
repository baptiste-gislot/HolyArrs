package releasename

import "testing"

// A lower-case ".divx" at the end is a video file's extension.
func TestParseDivxFile(t *testing.T) {
	for name, want := range map[string]struct {
		title, codec, group string
		season, episode     int
	}{
		"Harbor Lights - S01E01 - The Long Way Home.divx": {"Harbor Lights", "divx", "", 1, 1},
		"Harbor.Lights.S01E02.DVDRip.XviD-GRP.divx":       {"Harbor Lights", "xvid", "GRP", 1, 2},
		"Harbor.Lights.S01E03.720p.WEB.x264-GRP.divx":     {"Harbor Lights", "h264", "GRP", 1, 3},
		"Copper Valley (2004).divx":                       {"Copper Valley", "divx", "", 0, 0},
		"copper.valley.2004.dvdrip.divx":                  {"copper valley", "divx", "", 0, 0},
	} {
		r := Parse(name, Hints{})
		if r.Title.Value != want.title || r.Codec.Value != want.codec || r.Group.Value != want.group || r.IsShow() != (want.season > 0) {
			t.Errorf("%s: title %q, codec %q, group %q, show %v", name, r.Title.Value, r.Codec.Value, r.Group.Value, r.IsShow())
		}
		if want.season > 0 && (r.Show == nil || len(r.Show.Episodes) != 1 || r.Show.Episodes[0] != want.episode) {
			t.Errorf("%s: show %+v", name, r.Show)
		}
	}
	if r := Parse("Copper.Valley.2004.x264.divx.ts", Hints{}); r.Title.Value != "Copper Valley" || r.Source.Value == "telesync" {
		t.Errorf("divx.ts: title %q, source %q", r.Title.Value, r.Source.Value)
	}
	if r := Parse("Copper.Valley.2004.exe.divx", Hints{}); !r.Has("executable") {
		t.Error("a program before the extension is not seen")
	}
}

// "DivX" in a release name is the codec, not an extension.
func TestParseDivxCodecStays(t *testing.T) {
	for _, name := range []string{"Copper.Valley.2004.DVDRip.DivX", "Copper.Valley.2004.DVDRip.DIVX", "Copper.Valley.2004.DVDRip.DivX-GRP", "Copper.Valley.2004.DVDRip.DivX.avi"} {
		r := Parse(name, Hints{})
		if r.Title.Value != "Copper Valley" || r.Year.Value != 2004 || r.Source.Value != "dvd" || r.Codec.Value != "divx" {
			t.Errorf("%s: title %q, year %d, source %q, codec %q", name, r.Title.Value, r.Year.Value, r.Source.Value, r.Codec.Value)
		}
	}
	for name, want := range map[string]bool{`[1/8] "Harbor Lights - 02.divx" yEnc`: true, `[1/8] "Harbor Lights - 02.DivX" yEnc`: false} {
		if _, ok := QuotedFile(name); ok != want {
			t.Errorf("%s: a file %v, want %v", name, ok, want)
		}
	}
	if r := Parse("Copper.Valley.2004.DivX.TS", Hints{}); r.Source.Value != "telesync" || r.Codec.Value != "divx" {
		t.Errorf("DivX.TS: source %q, codec %q", r.Source.Value, r.Codec.Value)
	}
}

// Right after a running number it is the extension in any case. A year keeps
// its meaning in any case: "2004.divx" is the year and the codec.
func TestParseDivxAfterRunningNumber(t *testing.T) {
	for name, want := range map[string]int{"[G] Mashle - 05.DIVX": 5, "[G]_Mashle_-_05v2.DivX": 5, "Mashle - 105.DIVX": 105} {
		r := Parse(name, Hints{Show: true})
		if r.Show == nil || len(r.Show.Absolute) != 1 || r.Show.Absolute[0] != want || r.Title.Value != "Mashle" || r.Codec.Value != "divx" {
			t.Errorf("%s: title %q, codec %q, show %+v", name, r.Title.Value, r.Codec.Value, r.Show)
		}
	}
	for _, name := range []string{"Copper.Valley.2004.DivX", "Copper Valley 2004.DivX", "Copper Valley - 2004.DIVX",
		"Copper.Valley.2004.divx", "Copper Valley 2004.divx", "Copper_Valley_2004.divx", "Copper Valley [2004].divx", "Copper Valley 2004 .divx"} {
		if r := Parse(name, Hints{}); r.Title.Value != "Copper Valley" || r.Year.Value != 2004 || r.IsShow() || r.Codec.Value != "divx" {
			t.Errorf("%s: title %q, year %d, show %v, codec %q", name, r.Title.Value, r.Year.Value, r.IsShow(), r.Codec.Value)
		}
	}
}

// A music release has no video codec: the ending is no part of the album's name.
func TestParseDivxMusicVideo(t *testing.T) {
	for _, ext := range []string{".divx", ".DivX"} {
		if r := Parse("Copper Band - Live in Berlin"+ext, Hints{Music: true}); r.Music == nil || r.Music.Album != "Live in Berlin" {
			t.Errorf("%s: %+v", ext, r.Music)
		}
	}
}

package mediafiles

import (
	"reflect"
	"strings"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/releasename"
)

func dungeonLib(more ...TitleRef) []TitleRef {
	return append([]TitleRef{{ID: 1, Name: "Dungeon People", Aliases: []string{"Dungeon no Naka no Hito"}, Year: 2024, Kind: "show"}}, more...)
}

func TestParseForLibraryReadsAWholeShow(t *testing.T) {
	for _, c := range []struct{ name, group string }{
		{"[RUbaDUB] Dungeon People (Complete) (1080p) (Dual Audio)", "RUbaDUB"},
		{"[Chihiro] Dungeon People [Blu-ray 1080p HEVC FLAC]", "Chihiro"},
		{"[NH] Dungeon People (WEB 1080p x264 10-bit) [Dual-Audio]", "NH"},
		{"Dungeon People (Complete) (1080p) (Dual Audio)", ""},
		{"[Erai-raws] Dungeon People [Batch] [1080p]", "Erai-raws"},
		{"[Erai-raws] Dungeon People [1080p][Multiple Subtitle] [Batch]", "Erai-raws"},
		{"[Lab Fansub] Dungeon no Naka no Hito [1080p Batch]", "Lab Fansub"},
		{"[NH] Dungeon People (Dungeon no Naka no Hito) [1080p]", "NH"},
		{"[NH] Dungeon People (2024) [1080p]", "NH"},
		// Streaming services and other tags release groups write.
		{"[Yameii] Dungeon People [English Dub] [CR WEB-DL 1080p]", "Yameii"},
		{"[Erai-raws] Dungeon People [1080p CR WEB-DL AVC AAC][MultiSub][Batch]", "Erai-raws"},
		{"[EMBER] Dungeon People (2024) [BDRip] [1080p Dual Audio HEVC 10 bits DDP5.1]", "EMBER"},
		{"[G] Dungeon People (CR WEB-DL 1080p AVC AAC)", "G"},
		{"[G] Dungeon People (HIDIVE ADN BILI FUNi B-Global U-NEXT ABEMA HULU 1080p)", "G"},
		{"[G] Dungeon People [BD-Rip 1080p 10bits 23.976fps CRF18 Main10 Dolby Vision][VOSTFR][E-Subs][Softsubs][JP][Uncut][Lossless]", "G"},
		// Complete packs that carry extras too.
		{"[G] Dungeon People (Complete) (1080p) [Extras]", "G"},
		{"[G] Dungeon People (Complete) + Extras [BD 1080p]", "G"},
		{"[G] Dungeon People [Batch] [1080p] [+Extras]", "G"},
		{"[G] Dungeon People + Extras [BD 1080p]", "G"},
		{"[G] Dungeon People [BD 1080p] + Bonus", "G"},
		{"[NH] Dungeon People [1080p][简繁内嵌]", "NH"},
		{"[NH] Dungeon People [BD 1080p HEVC FLAC 2.0][Dual-Audio][Multi-Subs][v2]", "NH"},
	} {
		p := ParseForLibrary(c.name, releasename.Hints{Show: true}, dungeonLib())
		if p.Kind.Value != releasename.KindComplete || p.Show == nil || !p.Show.NoSeason || p.Group.Value != c.group || p.Original != c.name || p.Resolution.Value != 1080 {
			t.Errorf("%s: kind %s, show %+v, group %q, original %q, %dp", c.name, p.Kind.Value, p.Show, p.Group.Value, p.Original, p.Resolution.Value)
			continue
		}
		if m := MatchRelease(p, dungeonLib()); m.Title == nil || m.Title.ID != 1 {
			t.Errorf("%s: read as %q, %s", c.name, p.Title.Value, m.Detail)
		}
	}
}

// A name that may be something else stays as releasename.Parse reads it.
func TestParseForLibraryKeepsOtherNamesAsTheyAre(t *testing.T) {
	movie := TitleRef{ID: 2, Name: "Dungeon People", Year: 2019, Kind: "movie"}
	twin := TitleRef{ID: 3, Name: "Dungeon People", Year: 2001, Kind: "show"}
	for _, c := range []struct {
		name string
		lib  []TitleRef
	}{
		{"[Chihiro] Dungeon People [Blu-ray 1080p HEVC FLAC]", dungeonLib(movie)},
		{"[Chihiro] Dungeon People [Blu-ray 1080p HEVC FLAC]", dungeonLib(twin)},
		{"[NH] Dungeon People (2019) [1080p]", dungeonLib()},
		{"[NH] Dungeon People (2024) [1080p]", []TitleRef{{ID: 1, Name: "Dungeon People", Kind: "show"}}},
		{"[NH] Dungeon People Movie [1080p]", dungeonLib()},
		{"[NH] Dungeon People (Movie) [1080p]", dungeonLib()},
		{"[NH] Dungeon People [Film 1080p]", dungeonLib()},
		{"[NH] Dungeon People OVA [1080p]", dungeonLib()},
		{"[NH] Dungeon People (OVA BD 1080p)", dungeonLib()},
		{"[NH] Gekijouban Dungeon People [1080p]", dungeonLib()},
		{"[NH] Dungeon People (Gekijouban 1080p)", dungeonLib()},
		{"[NH] Dungeon People [Vol.1 BD 1080p]", dungeonLib()},
		{"[NH] Dungeon People Trailer [1080p]", dungeonLib()},
		{"[NH] Dungeon People Returns [1080p]", dungeonLib()},
		{"[NH] Dungeon People [1080p].mkv", dungeonLib()},
		{"[NH] Dungeon People Extras [1080p]", dungeonLib()},
		{"[NH] Dungeon People [Extras] [1080p]", dungeonLib()},
		{"[NH] Dungeon People [1080p] [Bonus]", dungeonLib()},
		{"[NH] Dungeon People Featurettes [1080p]", dungeonLib()},
		{"[1080p] Dungeon People", dungeonLib()},
		{"Dungeon People 1080p WEB-DL", dungeonLib()},
		{"Dungeon.People.COMPLETE.BLURAY-GRP", dungeonLib()},
		{"[NH] Dungeon People S01 [1080p]", dungeonLib()},
		{"[NH] Dungeon People (Season 1) [1080p]", dungeonLib()},
		{"[SubsPlease] Dungeon People (01-12) (1080p) [Batch]", dungeonLib()},
		{"[NH] Dungeon People - 05 [1080p]", dungeonLib()},
		{"Dungeon People Complete Series 1080p", dungeonLib()},
	} {
		h := releasename.Hints{Show: true}
		if got, want := ParseForLibrary(c.name, h, c.lib), releasename.Parse(c.name, h); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: read as %s %q %+v, want %s %q", c.name, got.Kind.Value, got.Title.Value, got.Show, want.Kind.Value, want.Title.Value)
		}
	}
	for _, h := range []releasename.Hints{{}, {Music: true}} {
		const name = "[RUbaDUB] Dungeon People (Complete) (1080p) (Dual Audio)"
		if got := ParseForLibrary(name, h, dungeonLib()); !reflect.DeepEqual(got, releasename.Parse(name, h)) {
			t.Errorf("hints %+v: read as %s %q", h, got.Kind.Value, got.Title.Value)
		}
	}
}

// "Batch" and "Movie" in the show's own name are title words.
func TestWholeShowKeepsPackWordsOfTheTitle(t *testing.T) {
	for _, c := range []struct {
		name, show string
		taken      bool
	}{
		{"[NH] The Last Batch [1080p]", "The Last Batch", true},
		{"[NH] The Last Batch [1080p]", "The Last", false},
		{"[NH] The Last Batch [Batch] [1080p]", "The Last Batch", true},
		{"[NH] Movie Club [1080p]", "Movie Club", true},
		{"[NH] Movie Club (Movie) [1080p]", "Movie Club", false},
		{"The Last (Complete Guide) (1080p)", "The Last", false},
	} {
		lib := []TitleRef{{ID: 1, Name: c.show, Kind: "show"}}
		p := ParseForLibrary(c.name, releasename.Hints{Show: true}, lib)
		if got := MatchRelease(p, lib).Title != nil; got != c.taken {
			t.Errorf("%s for %s: matched %v, read as %s %q", c.name, c.show, got, p.Kind.Value, p.Title.Value)
		}
	}
}

func TestMatchEpisodesOfAWholeShow(t *testing.T) {
	p := ParseForLibrary("[Chihiro] Dungeon People [Blu-ray 1080p HEVC FLAC]", releasename.Hints{Show: true}, dungeonLib())
	one := []EpisodeRef{{ItemID: 9, Season: 0, Episode: 1}, {ItemID: 1, Season: 1, Episode: 1}, {ItemID: 2, Season: 1, Episode: 2}}
	if found, why := MatchEpisodes(p, OrderAired, one); why != "" || len(found) != 2 || found[0].ItemID != 1 {
		t.Errorf("one season: %+v %q", found, why)
	}
	two := append(one[:3:3], EpisodeRef{ItemID: 3, Season: 2, Episode: 1})
	parts := []EpisodeRef{{ItemID: 1, Season: 1, Episode: 1}, {ItemID: 2, Season: 1, Episode: 2, AltSeason: 2, AltEpisode: 1}}
	for _, eps := range [][]EpisodeRef{two, parts} {
		if found, why := MatchEpisodes(p, OrderAired, eps); len(found) != 0 || !strings.Contains(why, "the show has several") {
			t.Errorf("several seasons: %+v %q", found, why)
		}
	}
	// "Complete Series" says it holds them all.
	all := releasename.Parse("Dungeon People Complete Series 1080p", releasename.Hints{Show: true})
	if found, why := MatchEpisodes(all, OrderAired, two); why != "" || len(found) != 3 {
		t.Errorf("complete series: %+v %q", found, why)
	}
}

// What stands after the tags counts too: another season, a part or some
// episodes are never the whole show, however the name is read.
func TestWholeShowLooksPastTheTags(t *testing.T) {
	for _, name := range []string{
		"[G] Dungeon People [1080p] [2nd Season]",
		"[G] Dungeon People [1080p] [Second Season]",
		"[G] Dungeon People [1080p] [Season Two]",
		"[G] Dungeon People [1080p] [II]",
		"[G] Dungeon People [1080p] [2nd Cour]",
		"[G] Dungeon People [1080p] [Part II]",
		"[G] Dungeon People (Second Season 1080p)",
		"[G] Dungeon People (1080p) [Episodes 01-06] [Batch]",
		"[G] Dungeon People [1080p] [01-06]",
		"[G] Dungeon People [1080p] [01 ~ 06]",
		"[G] Dungeon People [1080p] [05]",
		"[G] Dungeon People [1 to 6 1080p]",
	} {
		if p := ParseForLibrary(name, releasename.Hints{Show: true}, dungeonLib()); p.Kind.Value == releasename.KindComplete {
			t.Errorf("%s: read as the whole of %q", name, p.Title.Value)
		}
	}
	// Bit depth, sound channels and a checksum are no episode numbers.
	const name = "[G] Dungeon People [BD 1080p x265-10-bit AAC 2.0][10-bit][5.1][A1B2C3D4]"
	if p := ParseForLibrary(name, releasename.Hints{Show: true}, dungeonLib()); p.Kind.Value != releasename.KindComplete {
		t.Errorf("%s: read as %s %q", name, p.Kind.Value, p.Title.Value)
	}
}

func TestWholeShowIsNeverAnAlbum(t *testing.T) {
	for _, c := range []struct {
		name  string
		taken bool
	}{
		{"[Nipponsei] Dungeon People [FLAC]", false},
		{"[Nipponsei] Dungeon People [MP3 320]", false},
		{"[Nipponsei] Dungeon People [320kbps]", false},
		{"[GRP] Dungeon People (Complete) [FLAC]", false},
		{"Dungeon People (Complete) (MP3)", false},
		{"[GRP] Dungeon People [WEB FLAC]", false},
		{"[GRP] Dungeon People [BD FLAC]", true},
		{"[GRP] Dungeon People [WEB x264 FLAC]", true},
	} {
		h := releasename.Hints{Show: true}
		p := ParseForLibrary(c.name, h, dungeonLib())
		if taken := p.Kind.Value == releasename.KindComplete; taken != c.taken || !taken && !reflect.DeepEqual(p, releasename.Parse(c.name, h)) {
			t.Errorf("%s: read as %s %q", c.name, p.Kind.Value, p.Title.Value)
		}
	}
}

// A word the reading does not know may name anything else, so the name is left
// as it was.
func TestWholeShowRefusesUnknownWords(t *testing.T) {
	names := []string{"[喵萌奶茶] 葬送的芙莉莲 剧场版 / Dungeon People [1080p]"}
	for _, beside := range []string{
		"剧场版 [WEB 1080p x264]", "第二季 [1080p]", "第05集 [1080p]", "特典映像 [1080p]", "第1-12話 [1080p]", "総集編 [1080p]",
		"実写版 [1080p]", "前編 [1080p]", "上巻 [1080p]", "극장판 [1080p]", "2기 [1080p]",
		"[WEB 1080p x264] [Live Action]", "[WEB 1080p x264] [Recap]", "[1080p] [Preview]", "[1080p] [TV-2]", "[1080p] [Ep 5]", "[1080p] [1979]",
		"[1080p] [Making Of]", "[1080p] [Creditless]", "[1080p] [NCOP1]", "[1080p] [Concert]", "[1080p] [Interview]", "[1080p] [Promo]",
		"[1080p] [Deleted Scenes]", "[1080p] [Behind the Scenes]", "[1080p] [Bonuses]", "[1080p] [Shorts]", "[1080p] [Omake]",
		"[1080p] [Picture Drama]", "[1080p] [Stage Play]", "[1080p] [SPs]", "[1080p] [Menus]", "[1080p] [Arc 2]", "[1080p] [Box 1]",
		"[BD BOX 2] [1080p]", "[D1] [1080p]", "[BD1] [1080p]", "[Batch 2] [1080p]", "[1080p] [Manga]", "[Artbook] [1080p]",
		"[1080p].exe", "[1080p].zip", "[1080p].iso", ".mkv [1080p]", "[1080p] [RAW]", "[1080p] [Weekly]", "[1080p] [Global]", "[1080p] [Vision]", "[Trailer] (Complete) [1080p]", "(Complete) [1080p] [Sample]",
	} {
		names = append(names, "[GRP] Dungeon People "+beside)
	}
	for _, name := range names {
		if p := ParseForLibrary(name, releasename.Hints{Show: true}, dungeonLib()); p.Kind.Value == releasename.KindComplete {
			t.Errorf("%s: read as the whole of %q", name, p.Title.Value)
		}
	}
}

// The year in a name settles which of a show and a movie of one name it is.
func TestWholeShowOfTheYearInTheName(t *testing.T) {
	lib := []TitleRef{{ID: 1, Name: "Fargo", Year: 2014, Kind: "show"}, {ID: 2, Name: "Fargo", Year: 1996, Kind: "movie"}}
	for name, taken := range map[string]bool{"[G] Fargo (2014) [1080p]": true, "[G] Fargo (1996) [1080p]": false, "[G] Fargo [1080p]": false} {
		if p := ParseForLibrary(name, releasename.Hints{Show: true}, lib); (p.Kind.Value == releasename.KindComplete) != taken {
			t.Errorf("%s: read as %s", name, p.Kind.Value)
		}
	}
}

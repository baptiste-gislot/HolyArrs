package sources

import (
	"context"
	"net/url"
	"reflect"
	"slices"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/releasename"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

const (
	groupPack    = "[RUbaDUB] Copper Valley (Complete) (WEB 1080p x264) (Dual Audio)"
	completePack = "Copper.Valley.Complete.Series.1080p.WEB-DL.H.264-QUILL"
)

// oneSeason leaves the fixture show with its first season only.
func oneSeason(t *testing.T, f showFix) {
	t.Helper()
	for _, q := range []string{"DELETE FROM slots WHERE item_id IN (SELECT id FROM items WHERE part_id = ?)", "DELETE FROM items WHERE part_id = ?", "DELETE FROM parts WHERE id = ?"} {
		exec(t, f.fixture, q, f.parts[2])
	}
}

// With the settings as they come, a pack that gives no season is taken like a
// season pack for a show of one season, and not for a show of two.
func TestSearchTakesAWholeShowOfOneSeason(t *testing.T) {
	for _, c := range []struct {
		name  string
		prep  func(showFix)
		taken bool
		code  string
	}{
		{groupPack, func(f showFix) { oneSeason(t, f) }, true, ""},
		{completePack, func(f showFix) { oneSeason(t, f) }, true, ""},
		{groupPack, nil, false, "match.episode"},
		{completePack, nil, false, "match.several_seasons"},
		{groupPack, func(f showFix) {
			oneSeason(t, f)
			exec(t, f.fixture, "UPDATE titles SET name = 'Copper Valley', year = 1987 WHERE kind = 'movie'")
		}, false, "match.namesake"},
	} {
		ts := &tvServer{answer: func(url.Values) []string { return []string{c.name + "|3600"} }}
		f := seedShow(t, ts.start(t), nil)
		if c.prep != nil {
			c.prep(f)
		}
		runKind(t, f.fixture, &Searcher{Store: f.s}, jobs.KindSearchSeason, &domain.Subject{Type: "part", ID: f.parts[1]}, map[string]any{"version_id": f.verID})
		rel := relByName(t, f.fixture, c.name)
		if taken := rel.State == "chosen" && len(PickSlots(rel)) == 3; taken != c.taken || c.code != "" && !hasCode(rel, c.code) {
			t.Errorf("%s: %s %v %v, want taken %v %s", c.name, rel.State, PickSlots(rel), reasonCodes(rel), c.taken, c.code)
		}
	}
}

func TestSearchTakesAWholeShowAFewEpisodesAtATime(t *testing.T) {
	for _, one := range []bool{true, false} {
		ts := &tvServer{answer: func(url.Values) []string { return []string{groupPack + "|3600"} }}
		f := seedShow(t, ts.start(t), nil)
		packWindowShow(t, f)
		if one {
			oneSeason(t, f)
		}
		runKind(t, f.fixture, &Searcher{Store: f.s, PackReady: ready(true)}, jobs.KindSearchSlot, &domain.Subject{Type: "slot", ID: f.slots["S01E01"]}, nil)
		rel := relByName(t, f.fixture, groupPack)
		if taken := rel.State == "chosen" && slices.Equal(PickSlots(rel), []int64{f.slots["S01E01"], f.slots["S01E02"]}); taken != one {
			t.Errorf("one season %v: %s %v %v", one, rel.State, PickSlots(rel), reasonCodes(rel))
		}
	}
}

// A feed is read against the whole Library.
func TestFeedMatchesAWholeShow(t *testing.T) {
	show := mediafiles.TitleRef{ID: 1, Name: "Copper Valley", Kind: "show"}
	movie := mediafiles.TitleRef{ID: 2, Name: "Copper Valley", Year: 1987, Kind: "movie"}
	if m := matchFeedItem(Item{Title: groupPack}, []mediafiles.TitleRef{show}, true, false); m.Title == nil || m.Title.ID != 1 {
		t.Errorf("show: %+v", m)
	}
	if m := matchFeedItem(Item{Title: groupPack}, []mediafiles.TitleRef{show, movie}, true, false); m.Title != nil && m.Title.ID == 1 {
		t.Errorf("a movie has the name too: %+v", m)
	}
}

// An album named like a show goes on to the album step.
func TestFeedLeavesAnAlbumToTheArtist(t *testing.T) {
	refs := []mediafiles.TitleRef{{ID: 1, Name: "Nana", Kind: "show"}, {ID: 2, Name: "Nana", Kind: "artist"}}
	for _, name := range []string{"[GRP] Nana (Complete) [FLAC]", "Nana (Complete) [FLAC]", "[Nipponsei] Nana [FLAC]", "[Nipponsei] Nana [MP3 320]", "Nana - Discography (Complete) [FLAC]"} {
		want := mediafiles.MatchRelease(releasename.Parse(name, releasename.Hints{Music: true}), refs)
		got := matchFeedItem(Item{Title: name}, refs, true, true)
		t.Logf("%s: album step gives %+v", name, want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, the album step gives %+v", name, got, want)
		}
	}
}

// An episode search takes no season pack, so no whole show either.
func TestEpisodeSearchRefusesAWholeShow(t *testing.T) {
	for _, name := range []string{groupPack, completePack} {
		ts := &tvServer{answer: func(url.Values) []string { return []string{name + "|3600"} }}
		f := seedShow(t, ts.start(t), nil)
		oneSeason(t, f)
		runKind(t, f.fixture, &Searcher{Store: f.s}, jobs.KindSearchSlot, &domain.Subject{Type: "slot", ID: f.slots["S01E01"]}, nil)
		if rel := relByName(t, f.fixture, name); rel.State != "refused" || !hasCode(rel, "match.season_pack") {
			t.Errorf("%s: %s %v", name, rel.State, reasonCodes(rel))
		}
	}
}

// Good copies stay: a whole show no better than them is not taken, also with
// one episode missing.
func TestWholeShowLeavesGoodFiles(t *testing.T) {
	for _, have := range [][]string{{"S01E01", "S01E02", "S01E03"}, {"S01E01", "S01E02"}} {
		ts := &tvServer{answer: func(url.Values) []string { return []string{completePack + "|3600"} }}
		f := seedShow(t, ts.start(t), nil)
		oneSeason(t, f)
		for _, e := range have {
			addFile(t, f, f.slots[e], "Copper.Valley."+e+".1080p.BluRay.x264-GRP")
			exec(t, f.fixture, "UPDATE slots SET state = 'better_wanted' WHERE id = ?", f.slots[e])
		}
		runKind(t, f.fixture, &Searcher{Store: f.s}, jobs.KindSearchSeason, &domain.Subject{Type: "part", ID: f.parts[1]}, map[string]any{"version_id": f.verID, "by_hand": true})
		// The season search and the episode searches after it each store a row.
		rels, err := database.Select[domain.Release](context.Background(), f.s.Read(), "releases", "name = ? ORDER BY id", completePack)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(rels, func(r domain.Release) bool { return hasCode(r, "match.pack_share") }) {
			t.Errorf("with %v: not judged as a season pack: %d rows", have, len(rels))
		}
		for _, rel := range rels {
			if rel.State != "refused" || hasCode(rel, "match.several_seasons") {
				t.Errorf("with %v: %s %v", have, rel.State, reasonCodes(rel))
			}
		}
		for _, e := range have {
			if st := f.state(t, e); st != mediafiles.SlotBetterWanted {
				t.Errorf("with %v: %s is %s", have, e, st)
			}
		}
	}
}

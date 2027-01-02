package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

const (
	smallerPack = "Copper.Valley.S01.MULTi.1080p.WEBRiP.x265-T3KASHi"
	asGoodCopy  = "1080p.WEB-DL.H.264-A"
	lowerCopy   = "720p.HDTV.x264-B"
	betterCopy  = "2160p.BluRay.REMUX.HEVC-C"
)

// rowSays is what a listed row says under a code, or "".
func rowSays(v ReleaseView, code string) string {
	for _, r := range v.Reasons {
		if r.Code == code {
			return r.Text
		}
	}
	return ""
}

// haveCopy gives an episode a copy that is good enough.
func haveCopy(t *testing.T, f showFix, label, copyOf string) {
	t.Helper()
	addFile(t, f, f.slots[label], "Copper.Valley."+label+"."+copyOf)
	exec(t, f.fixture, "UPDATE slots SET state = 'in_library' WHERE id = ?", f.slots[label])
}

func protect(t *testing.T, f showFix, label string) {
	t.Helper()
	exec(t, f.fixture, "UPDATE files SET protected = 1 WHERE id = (SELECT file_id FROM slots WHERE id = ?)", f.slots[label])
}

// A season pack picked by hand over copies as good, or better ones, replaces
// them all once the person chooses it anyway, and the row names them first.
// Protected copies are not among them.
func TestChooseAnyway_SeasonPackReplacesEveryEpisode(t *testing.T) {
	labels := []string{"S01E01", "S01E02", "S01E03"}
	all := []string{asGoodCopy, asGoodCopy, asGoodCopy}
	for _, c := range []struct {
		name      string
		files     []string
		protected []string
		some      bool                      // Settings > Search takes a pack when only some episodes gain
		later     func(*testing.T, showFix) // after the list was made
		want      []string                  // episodes taken
		row       []string                  // episodes the row is for, want when nil
		says      string                    // the line about what is replaced too
		noGain    string                    // what the row says of the copies
		kept      string                    // named as protected, before and after the pick
		left      string                    // what the pick says it left out
		force     bool                      // needs the confirmation
	}{
		{name: "one gains", files: []string{asGoodCopy, asGoodCopy, lowerCopy}, want: labels, force: true,
			says: "choosing it replaces S01E01-E03, also better copies", noGain: "S01E01, S01E02 already have a copy as good ("},
		{name: "two gain", files: []string{lowerCopy, asGoodCopy, lowerCopy}, want: labels, force: true,
			says: "choosing it replaces S01E01-E03, also better copies", noGain: "S01E02 already has a copy as good ("},
		{name: "better copies", files: []string{betterCopy, asGoodCopy, betterCopy}, want: labels, force: true,
			says: "choosing it replaces S01E01-E03, also better copies", noGain: "S01E01, S01E03 already have a better copy; S01E02 already has a copy as good ("},
		{name: "none gains", files: all, want: labels, force: true, says: "choosing it replaces S01E01-E03, also better copies", noGain: "S01E01-E03 already have a copy as good ("},
		{name: "none gains, some is enough", files: all, some: true, want: labels, force: true, says: "choosing it replaces S01E01-E03, also better copies", noGain: "S01E01-E03 already have a copy as good"},
		{name: "some is enough, one gains", files: []string{asGoodCopy, asGoodCopy, lowerCopy}, some: true, want: []string{"S01E03"}, noGain: "S01E01, S01E02 already have a copy as good"},
		{name: "protected stays", files: []string{asGoodCopy, betterCopy, lowerCopy}, protected: []string{"S01E01"}, want: labels[1:], force: true,
			says: "choosing it replaces S01E02, S01E03, also better copies", noGain: "gain: S01E02 already has a better copy (", kept: "S01E01 has a protected copy and stays"},
		{name: "a protected copy that would gain stays too", files: []string{lowerCopy, lowerCopy, lowerCopy}, protected: labels[:2], want: labels[2:], kept: "S01E01, S01E02 have a protected copy and stay"},
		{name: "one left beside protected ones", files: []string{asGoodCopy, asGoodCopy, asGoodCopy}, protected: labels[:2], want: labels[2:], force: true,
			says: "choosing it replaces S01E03, also better copies", noGain: "gain: S01E03 already has a copy as good (", kept: "S01E01, S01E02 have a protected copy and stay"},
		{name: "protected after the list was made", files: all, want: labels[1:], row: labels, force: true, kept: "S01E01 has a protected copy",
			later: func(t *testing.T, f showFix) { protect(t, f, "S01E01") }, says: "choosing it replaces S01E01-E03, also better copies"},
		{name: "named, and better after the list was made", files: []string{lowerCopy, asGoodCopy, lowerCopy}, want: labels, force: true,
			later: func(t *testing.T, f showFix) { haveCopy(t, f, "S01E01", betterCopy) }, says: "choosing it replaces S01E01-E03, also better copies"},
		{name: "a better copy came after the list was made", files: []string{"", asGoodCopy, lowerCopy}, want: labels[1:], row: labels, force: true, left: "S01E01 already has a better copy",
			later: func(t *testing.T, f showFix) { haveCopy(t, f, "S01E01", betterCopy) }, says: "choosing it replaces S01E02, S01E03, also better copies"},
		{name: "a lower copy came after the list was made", files: []string{"", asGoodCopy, lowerCopy}, want: labels, force: true,
			later: func(t *testing.T, f showFix) { haveCopy(t, f, "S01E01", lowerCopy) }, says: "choosing it replaces S01E02, S01E03, also better copies"},
		{name: "one open, the rest busy", files: []string{asGoodCopy, asGoodCopy, lowerCopy}, want: labels[2:], row: labels, force: true,
			later: func(t *testing.T, f showFix) {
				exec(t, f.fixture, "UPDATE slots SET state = 'downloading' WHERE id IN (?, ?)", f.slots["S01E01"], f.slots["S01E02"])
			}, says: "choosing it replaces S01E01-E03, also better copies"},
		{name: "all gain", files: []string{lowerCopy, lowerCopy, lowerCopy}, want: labels},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, sr, rel := seasonSearchRel(t, smallerPack, func(f showFix) {
				if c.some {
					setSetting(t, f.fixture, SettingPackUpgrade, "any")
				}
				for i, l := range labels {
					if c.files[i] != "" {
						haveCopy(t, f, l, c.files[i])
					}
				}
				for _, l := range c.protected {
					protect(t, f, l)
				}
			})
			row := releaseView(rel)
			if got := rowSays(row, "match.replaces_too"); got != c.says {
				t.Errorf("the row says %q, want %q", got, c.says)
			}
			if got := rowSays(row, "match.pack_share"); !strings.Contains(got, c.noGain) || c.noGain == "" && c.later == nil && got != "" {
				t.Errorf("the row says %q, want %q", got, c.noGain)
			}
			if got := rowSays(row, "match.protected_copies"); c.later == nil && got != c.kept {
				t.Errorf("the row says %q, want %q", got, c.kept)
			}
			if c.force && rowSays(row, "match.no_gain") != "" && !c.some {
				t.Errorf("the row says twice that no copy gains: %v", row.Reasons)
			}
			var listed []string
			for _, l := range labels {
				if slices.Contains(rel.MatchedSlotIDs, f.slots[l]) {
					listed = append(listed, l)
				}
			}
			if want := c.row; !slices.Equal(listed, want) && (want != nil || !slices.Equal(listed, c.want)) {
				t.Errorf("the row is for %v, want %v", listed, c.want)
			}
			if !slices.IsSorted(rel.MatchedSlotIDs) {
				t.Errorf("the row's episodes are out of order: %v", rel.MatchedSlotIDs)
			}
			if c.later != nil {
				c.later(t, f)
			}
			before := map[string]mediafiles.SlotState{}
			for _, l := range labels {
				before[l] = f.state(t, l)
			}
			ctx := context.Background()
			ch, err := sr.Choose(ctx, rel.ID, 0, false, domain.System)
			var nf *NeedsForceError
			if errors.As(err, &nf) != c.force && !errors.Is(err, ErrBusy) {
				t.Fatalf("without the confirmation: %v, want it asked %v", err, c.force)
			}
			if c.force {
				for _, l := range labels {
					if st := f.state(t, l); st != before[l] {
						t.Fatalf("%s moved to %s before the person confirmed", l, st)
					}
				}
				ch, err = sr.Choose(ctx, rel.ID, 0, true, domain.System)
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, l := range labels {
				if got := f.state(t, l) == mediafiles.SlotChosen; got != slices.Contains(c.want, l) {
					t.Errorf("%s chosen %v, want %v", l, got, slices.Contains(c.want, l))
				}
			}
			if left := strings.Join(ch.Warnings, " "); c.kept != "" && c.force && !strings.Contains(left, "left out: "+c.kept) {
				t.Errorf("the protected episodes are not named after the pick: %v", ch.Warnings)
			}
			if left := strings.Join(ch.Warnings, " "); !strings.Contains(left, c.left) {
				t.Errorf("the pick says %q, want %q", left, c.left)
			}
		})
	}
}

// With nothing named left to take, a confirmed pick takes no episode that got a
// better copy since.
func TestChooseAnyway_NothingNamedIsLeft(t *testing.T) {
	f, sr, rel := seasonSearchRel(t, smallerPack, func(f showFix) { haveCopy(t, f, "S01E01", asGoodCopy) })
	protect(t, f, "S01E01")
	haveCopy(t, f, "S01E02", betterCopy)
	haveCopy(t, f, "S01E03", betterCopy)
	var nf *NeedsForceError
	if ch, err := sr.Choose(context.Background(), rel.ID, 0, true, domain.System); !errors.As(err, &nf) || !strings.Contains(nf.Reasons[0], "S01E02 already has a better copy") {
		t.Errorf("chosen for %v: %v", ch.SlotIDs, err)
	}
}

// A pack whose name says no quality promises nothing, as the import would not
// let it replace a better copy. Only the episodes that gain are taken.
func TestChooseAnyway_NoQualityInTheName(t *testing.T) {
	f, sr, rel := seasonSearchRel(t, "Copper.Valley.S01.MULTi.x265-T3KASHi", func(f showFix) {
		haveCopy(t, f, "S01E01", betterCopy)
		haveCopy(t, f, "S01E02", betterCopy)
	})
	if got := rowSays(releaseView(rel), "match.replaces_too"); got != "" {
		t.Errorf("the row says %q", got)
	}
	_, _ = sr.Choose(context.Background(), rel.ID, 0, true, domain.System)
	for l, want := range map[string]mediafiles.SlotState{"S01E01": mediafiles.SlotInLibrary, "S01E02": mediafiles.SlotInLibrary, "S01E03": mediafiles.SlotChosen} {
		if st := f.state(t, l); st != want {
			t.Errorf("%s is %s, want %s", l, st, want)
		}
	}
}

// With packs of several seasons allowed, only the episodes that are really
// taken are said to be replaced: the other season's copies stay.
func TestChooseAnyway_OtherSeasonStays(t *testing.T) {
	f, sr, rel := seasonSearchRel(t, "Copper.Valley.S01-S02.1080p.WEBRiP.x265-T3KASHi", func(f showFix) {
		setSetting(t, f.fixture, SettingMultiSeason, "true")
		for _, l := range []string{"S01E01", "S01E02", "S01E03", "S02E01"} {
			haveCopy(t, f, l, asGoodCopy)
		}
	})
	row := releaseView(rel)
	if got := rowSays(row, "match.replaces_too"); got != "choosing it replaces S01E01-E03, also better copies" {
		t.Errorf("the row says %q", got)
	}
	if got := rowSays(row, "match.pack_share"); !strings.Contains(got, "S02E01 is in library") {
		t.Errorf("the row says %q", got)
	}
	if _, err := sr.Choose(context.Background(), rel.ID, 0, true, domain.System); err != nil {
		t.Fatal(err)
	}
	for l, want := range map[string]mediafiles.SlotState{"S01E01": mediafiles.SlotChosen, "S01E02": mediafiles.SlotChosen, "S01E03": mediafiles.SlotChosen, "S02E01": mediafiles.SlotInLibrary} {
		if st := f.state(t, l); st != want {
			t.Errorf("%s is %s, want %s", l, st, want)
		}
	}
}

// The list of one episode shows a season's pack for that episode only, as
// choosing it there takes no other.
func TestChooseAnyway_OneEpisodesList(t *testing.T) {
	f, sr, rel := seasonSearchRel(t, smallerPack, func(f showFix) {
		for _, l := range []string{"S01E01", "S01E02", "S01E03"} {
			haveCopy(t, f, l, asGoodCopy)
		}
		protect(t, f, "S01E03")
	})
	e2 := f.slots["S01E02"]
	list := func(query string) ReleaseView {
		t.Helper()
		rec := httptest.NewRecorder()
		(&Handlers{Store: f.s, Catalog: orderCatalog{title: mustTitle(t, f)}}).titleReleases(rec, httptest.NewRequest("GET", "/?"+query, nil))
		var body struct {
			Releases []ReleaseView `json:"releases"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Releases) != 1 {
			t.Fatalf("%s: %s %v", query, rec.Body, err)
		}
		return body.Releases[0]
	}
	if v := list("season=1"); rowSays(v, "match.replaces_too") == "" || rowSays(v, "match.protected_copies") == "" || len(v.SlotIDs) != 2 {
		t.Errorf("the season's row is for %v and says %v", v.SlotIDs, v.Reasons)
	}
	if v := list(fmt.Sprintf("slot_id=%d", e2)); rowSays(v, "match.replaces_too")+rowSays(v, "match.protected_copies") != "" || len(v.SlotIDs) != 0 || v.SlotID == nil || *v.SlotID != e2 {
		t.Errorf("the episode's row is for %v %v and says %v", v.SlotID, v.SlotIDs, v.Reasons)
	}
	if _, err := sr.Choose(context.Background(), rel.ID, e2, true, domain.System); err != nil {
		t.Fatal(err)
	}
	if a, b := f.state(t, "S01E01"), f.state(t, "S01E02"); a != mediafiles.SlotInLibrary || b != mediafiles.SlotChosen {
		t.Errorf("E01 is %s and E02 is %s", a, b)
	}
}

// A search that is not for a person's list still leaves the other episodes out.
func TestChooseAnyway_SearchByItselfIsAsBefore(t *testing.T) {
	_, sr, listed := seasonSearchRel(t, smallerPack, func(f showFix) {
		for i, l := range []string{"S01E01", "S01E02", "S01E03"} {
			haveCopy(t, f, l, []string{betterCopy, lowerCopy, lowerCopy}[i])
			exec(t, f.fixture, "UPDATE slots SET state = 'better_wanted' WHERE id = ?", f.slots[l])
		}
	})
	if len(listed.MatchedSlotIDs) != 3 {
		t.Fatalf("listed for %v", listed.MatchedSlotIDs)
	}
	ctx := context.Background()
	var part, ver int64
	if err := sr.Store.Read().QueryRow("SELECT i.part_id, s.version_id FROM slots s JOIN items i ON i.id = s.item_id WHERE s.id = ?", listed.MatchedSlotIDs[0]).Scan(&part, &ver); err != nil {
		t.Fatal(err)
	}
	runKind(t, fixture{s: sr.Store}, sr, jobs.KindSearchSeason, &domain.Subject{Type: "part", ID: part}, map[string]any{"version_id": ver})
	var n int
	if err := sr.Store.Read().QueryRowContext(ctx, "SELECT COUNT(*) FROM releases WHERE id != ? AND verdict LIKE '%replaces_too%'", listed.ID).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d rows of a search by itself say it replaces more (%v)", n, err)
	}
	if err := sr.Store.Read().QueryRowContext(ctx, "SELECT COUNT(*) FROM slots WHERE state = 'chosen'").Scan(&n); err != nil || n != 0 {
		t.Errorf("a search by itself took %d episodes (%v)", n, err)
	}
}

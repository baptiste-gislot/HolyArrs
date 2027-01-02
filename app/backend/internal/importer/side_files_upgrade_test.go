package importer_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/importer"
	"github.com/HolyArrs/holyarrs/app/backend/internal/subtitles"
)

const (
	shippedSub = "1\n00:00:01,000 --> 00:00:02,000\nShipped with the new release.\n"
	savedSub   = "1\n00:00:01,000 --> 00:00:02,000\nSaved for the old copy.\n"
)

// watchSubtitles turns side files on and lets the subtitles module hear Events.
func watchSubtitles(t *testing.T, st *database.Store) {
	t.Helper()
	if _, err := importer.SaveSideFiles(context.Background(), st, importer.SideFiles{On: true, Types: []string{"srt"}}, domain.System); err != nil {
		t.Fatal(err)
	}
	s := &subtitles.Service{Store: st}
	s.Enqueue = func(context.Context, string, *domain.Subject, map[string]any, string) error { return nil }
	st.OnEvent(s.OnEvent)
}

// subBeside writes a subtitle at path. With an origin it has a row, as one
// the app knows of; without, it is a file the app never saw.
func subBeside(t *testing.T, st *database.Store, lib, path, body, origin string, fileID int64) {
	t.Helper()
	writeSub(t, path, body)
	if origin == "" {
		return
	}
	rel, err := filepath.Rel(lib, path)
	if err != nil {
		t.Fatal(err)
	}
	rel = filepath.ToSlash(rel)
	if err := st.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := database.Insert(tx, "subtitles", &subtitles.Subtitle{FileID: fileID, Language: "en", Place: "beside",
			RelativePath: &rel, Origin: origin, State: "present", ScoreParts: []subtitles.Part{}, Sync: map[string]any{}}, domain.System)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func writeSub(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sidePath(video string) string {
	return strings.TrimSuffix(video, filepath.Ext(video)) + ".en.srt"
}

func wantSub(t *testing.T, path, body string) {
	t.Helper()
	if b, err := os.ReadFile(path); string(b) != body {
		t.Fatalf("%s: read %q (%v), want %q", path, b, err, body)
	}
}

// heldSubs is what the subtitles in the holding folder say.
func heldSubs(t *testing.T, lib string) string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(lib, importer.HoldingDir, "*", "*", "*.srt"))
	if err != nil {
		t.Fatal(err)
	}
	deeper, err := filepath.Glob(filepath.Join(lib, importer.HoldingDir, "*", "*", "*", "*.srt"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range append(paths, deeper...) {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
	return strings.Join(out, "|")
}

// An upgrade whose video keeps its name ships its own subtitle: the one the
// app saved for the old copy is held with it and the new one takes its place.
// A subtitle the app did not save stays.
func TestUpgradeWithSameNameKeepsTheNewSideFile(t *testing.T) {
	const release = "Dune.Part.Two.2024.1080p.WEB.H264.PROPER-HOLYARRS"
	const oldFile = "Dune - Part Two (2024) 1080p WEB"
	sameLength := strings.Repeat("x", len(shippedSub))
	for _, c := range []struct {
		name, old, origin string
		held              bool
	}{
		{"no old subtitle", "", "", false},
		{"saved by the app", savedSub, "fetched", true},
		{"saved by hand in the app", savedSub, "by_hand", true},
		{"saved and as long as the new one", sameLength, "fetched", true},
		{"found on disk", savedSub, "found", false},
		{"the user's own file", savedSub, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			st, lib, dl, dlID, oldID := importer.UpgradeWorld(t, release, oldFile)
			ctx := context.Background()
			if err := st.Write(ctx, func(tx *sql.Tx) error {
				_, err := tx.Exec("UPDATE files SET release_name = 'Dune.Part.Two.2024.1080p.WEB.H264-HOLYARRS' WHERE id = ?", oldID)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			watchSubtitles(t, st)
			target := filepath.Join(lib, "Dune - Part Two (2024)", oldFile+".en.srt")
			if c.old != "" {
				subBeside(t, st, lib, target, c.old, c.origin, oldID)
			}
			writeSub(t, filepath.Join(dl, release+".en.srt"), shippedSub)
			var logged bytes.Buffer
			out := log.Writer()
			log.SetOutput(&logged)
			defer log.SetOutput(out)
			imp, err := (&importer.Importer{Store: st}).Import(ctx, dlID, false, domain.System)
			if err != nil || imp.State != "done" {
				t.Fatalf("import %+v %v", imp, err)
			}
			want, held := shippedSub, ""
			if c.held {
				held = c.old
			} else if c.old != "" {
				want = c.old
			}
			wantSub(t, target, want)
			if n := strings.Count(logged.String(), "already in the Library"); want != shippedSub && n != 1 {
				t.Fatalf("the kept file was logged %d times", n)
			}
			// The last line about the new subtitle says whether it came.
			if got := strings.Contains(logged.String(), "was brought in"); got != c.held {
				t.Fatalf("logged as brought in after all: %v, want %v\n%s", got, c.held, logged.String())
			}
			if got := heldSubs(t, lib); got != held {
				t.Fatalf("held %q, want %q", got, held)
			}
		})
	}
}

// A failed upgrade leaves the old copy's subtitle where it was.
func TestFailedUpgradeKeepsTheOldSubtitle(t *testing.T) {
	const release = "Dune.Part.Two.2024.1080p.WEB.H264.PROPER-HOLYARRS"
	const oldFile = "Dune - Part Two (2024) 1080p WEB"
	st, lib, dl, dlID, oldID := importer.UpgradeWorld(t, release, oldFile)
	watchSubtitles(t, st)
	target := filepath.Join(lib, "Dune - Part Two (2024)", oldFile+".en.srt")
	subBeside(t, st, lib, target, savedSub, "fetched", oldID)
	writeSub(t, filepath.Join(dl, release+".en.srt"), shippedSub)
	fail := func(string, string) error { return errors.New("injected failure") }
	imp, err := (&importer.Importer{Store: st, Ops: importer.Ops{Link: fail, Copy: fail, Move: fail}}).Import(context.Background(), dlID, false, domain.System)
	if imp == nil || imp.State == "done" {
		t.Fatalf("setup: the import did not fail: %+v %v", imp, err)
	}
	wantSub(t, target, savedSub)
	if got := heldSubs(t, lib); got != "" {
		t.Fatalf("held %q", got)
	}
}

func TestPackUpgradeWithSameNamesKeepsTheNewSideFiles(t *testing.T) {
	st, lib, dlID, copies := importer.PackUpgradeWorld(t, 2)
	if len(copies) != 2 {
		t.Fatalf("setup: %+v", copies)
	}
	watchSubtitles(t, st)
	for _, c := range copies {
		subBeside(t, st, lib, sidePath(c.Target), savedSub, "fetched", c.OldID)
		writeSub(t, sidePath(c.Video), shippedSub)
	}
	// Each episode has its subtitle before the next one is announced.
	var there []int
	st.OnEvent(func(e domain.Event) {
		if e.Kind != "file_replaced" {
			return
		}
		n := 0
		for _, c := range copies {
			if b, _ := os.ReadFile(sidePath(c.Target)); string(b) == shippedSub {
				n++
			}
		}
		there = append(there, n)
	})
	imp, err := (&importer.Importer{Store: st}).Import(context.Background(), dlID, false, domain.System)
	if err != nil || imp.State != "done" {
		t.Fatalf("import %+v %v", imp, err)
	}
	for _, c := range copies {
		wantSub(t, sidePath(c.Target), shippedSub)
	}
	if !slices.Equal(there, []int{0, 1}) {
		t.Fatalf("placed at each replacement: %v", there)
	}
	if got := heldSubs(t, lib); got != savedSub+"|"+savedSub {
		t.Fatalf("held %q", got)
	}
}

func TestUpgradeThatDeletesAtOnceKeepsTheNewSideFile(t *testing.T) {
	st, lib, dlID, copies := importer.PackUpgradeWorld(t, 1)
	watchSubtitles(t, st)
	rules := importer.DefaultFileRules()
	rules.DeleteAtOnce = true
	if err := importer.SaveFileRules(context.Background(), st, rules, domain.System); err != nil {
		t.Fatal(err)
	}
	sub := sidePath(copies[0].Target)
	subBeside(t, st, lib, sub, savedSub, "fetched", copies[0].OldID)
	writeSub(t, sidePath(copies[0].Video), shippedSub)
	imp, err := (&importer.Importer{Store: st}).Import(context.Background(), dlID, false, domain.System)
	if err != nil || imp.State != "done" {
		t.Fatalf("import %+v %v", imp, err)
	}
	wantSub(t, sub, shippedSub)
}

// A source lying in the episode's own folder: the old saved subtitle is no
// side file of it, so the shipped one is placed once.
func TestByHandEpisodeReplaceFromItsFolderPlacesTheSideFileOnce(t *testing.T) {
	const name = "Copper.Valley.S01E01.1080p.WEB.H264-HOLYARRS"
	st, lib, season, slotID := importer.SeasonWorld(t)
	watchSubtitles(t, st)
	ctx := context.Background()
	loose := t.TempDir()
	im := &importer.Importer{Store: st, SavePath: loose}
	bring := func(src string, size int, replace bool) importer.ByHandResult {
		t.Helper()
		writeSub(t, src, strings.Repeat("v", size))
		res, err := im.ImportByHand(ctx, []importer.ByHandItem{{Path: src, SlotID: slotID, Replace: replace}}, domain.System)
		if err != nil || len(res) != 1 || res[0].Outcome != "placed" {
			t.Fatalf("import %+v %v", res, err)
		}
		return res[0]
	}
	first := bring(filepath.Join(loose, name+".mkv"), 4096, false)
	sub := sidePath(first.Target)
	subBeside(t, st, lib, sub, savedSub, "fetched", first.FileID)
	writeSub(t, filepath.Join(season, name+".en.srt"), shippedSub)
	if second := bring(filepath.Join(season, name+".mkv"), 8192, true); second.Target != first.Target {
		t.Fatalf("setup: the name changed: %s, %s", first.Target, second.Target)
	}
	wantSub(t, sub, shippedSub)
	if _, err := os.Stat(strings.TrimSuffix(sub, ".srt") + ".1.srt"); err == nil {
		t.Fatal("the shipped subtitle was placed twice")
	}
}

func TestByHandReplaceWithSameNameKeepsTheNewSideFile(t *testing.T) {
	const name = "Dune.Part.Two.2024.2160p.WEB-DL"
	st, slotID := importer.MovieWorld(t)
	watchSubtitles(t, st)
	ctx := context.Background()
	loose := t.TempDir()
	im := &importer.Importer{Store: st, SavePath: loose}
	bring := func(dir string, size int, replace bool) importer.ByHandResult {
		t.Helper()
		src := filepath.Join(loose, dir, name+".mkv")
		writeSub(t, src, strings.Repeat("v", size))
		res, err := im.ImportByHand(ctx, []importer.ByHandItem{{Path: src, SlotID: slotID, Replace: replace}}, domain.System)
		if err != nil || len(res) != 1 || res[0].Outcome != "placed" {
			t.Fatalf("import %+v %v", res, err)
		}
		return res[0]
	}
	first := bring("first", 4096, false)
	var lib string
	if err := st.Read().QueryRow("SELECT lf.path FROM library_folders lf JOIN versions v ON v.library_folder_id = lf.id").Scan(&lib); err != nil {
		t.Fatal(err)
	}
	sub := sidePath(first.Target)
	subBeside(t, st, lib, sub, savedSub, "fetched", first.FileID)
	writeSub(t, filepath.Join(loose, "second", name+".en.srt"), shippedSub)
	if second := bring("second", 8192, true); second.Target != first.Target {
		t.Fatalf("setup: the name changed: %s, %s", first.Target, second.Target)
	}
	wantSub(t, sub, shippedSub)
	if got := heldSubs(t, lib); got != savedSub {
		t.Fatalf("held %q", got)
	}
}

// byHandMovie brings files in by hand for one movie slot.
func byHandMovie(t *testing.T) (st *database.Store, loose string, bring func(dir, file string, size int, replace bool) importer.ByHandResult) {
	t.Helper()
	st, slotID := importer.MovieWorld(t)
	loose, bring = byHand(t, st, slotID)
	return st, loose, bring
}

// byHand brings files in by hand for one slot, from folders under loose.
func byHand(t *testing.T, st *database.Store, slotID int64) (loose string, bring func(dir, file string, size int, replace bool) importer.ByHandResult) {
	t.Helper()
	watchSubtitles(t, st)
	loose = t.TempDir()
	im := &importer.Importer{Store: st, SavePath: loose}
	return loose, func(dir, file string, size int, replace bool) importer.ByHandResult {
		t.Helper()
		src := filepath.Join(loose, dir, file)
		writeSub(t, src, strings.Repeat("v", size))
		res, err := im.ImportByHand(context.Background(), []importer.ByHandItem{{Path: src, SlotID: slotID, Replace: replace}}, domain.System)
		if err != nil || len(res) != 1 || res[0].Outcome != "placed" {
			t.Fatalf("import %+v %v", res, err)
		}
		return res[0]
	}
}

// With no old subtitle in the way the shipped one is there when the import is
// announced, so the search that follows sees it.
func TestByHandReplaceHasTheSideFileWhenAnnounced(t *testing.T) {
	const movie, episode = "Dune.Part.Two.2024.1080p.WEB-DL", "Copper.Valley.S01E01.1080p.WEB.H264-HOLYARRS"
	for _, c := range []struct{ name, first, second string }{
		{"movie, new name", movie, "Dune.Part.Two.2024.2160p.WEB-DL"},
		{"movie, same name, no old subtitle", movie, movie},
		{"episode, new name", episode, "Copper.Valley.S01E01.2160p.WEB.H264-HOLYARRS"},
		{"episode, same name, no old subtitle", episode, episode},
	} {
		t.Run(c.name, func(t *testing.T) {
			var st *database.Store
			var slotID int64
			if c.first == movie {
				st, slotID = importer.MovieWorld(t)
			} else {
				st, _, _, slotID = importer.SeasonWorld(t)
			}
			loose, bring := byHand(t, st, slotID)
			first := bring("first", c.first+".mkv", 4096, false)
			writeSub(t, filepath.Join(loose, "second", c.second+".en.srt"), shippedSub)
			dir := filepath.Dir(first.Target)
			var there []bool
			st.OnEvent(func(e domain.Event) {
				if e.Kind != "import_done" {
					return
				}
				found := false
				paths, _ := filepath.Glob(filepath.Join(dir, "*.srt"))
				for _, p := range paths {
					b, _ := os.ReadFile(p)
					found = found || string(b) == shippedSub
				}
				there = append(there, found)
			})
			bring("second", c.second+".mkv", 8192, true)
			if !slices.Equal(there, []bool{true}) {
				t.Fatalf("there when announced: %v", there)
			}
		})
	}
}

// The video's ending may change while its subtitle's name stays.
func TestByHandReplaceOfAnMp4WithAnMkvKeepsTheNewSideFile(t *testing.T) {
	const name = "Dune.Part.Two.2024.1080p.WEB-DL"
	st, loose, bring := byHandMovie(t)
	first := bring("first", name+".mp4", 4096, false)
	var lib string
	if err := st.Read().QueryRow("SELECT lf.path FROM library_folders lf JOIN versions v ON v.library_folder_id = lf.id").Scan(&lib); err != nil {
		t.Fatal(err)
	}
	sub := sidePath(first.Target)
	subBeside(t, st, lib, sub, savedSub, "fetched", first.FileID)
	writeSub(t, filepath.Join(loose, "second", name+".en.srt"), shippedSub)
	second := bring("second", name+".mkv", 8192, true)
	if second.Target == first.Target || sidePath(second.Target) != sub {
		t.Fatalf("setup: %s, %s", first.Target, second.Target)
	}
	wantSub(t, sub, shippedSub)
	if got := heldSubs(t, lib); got != savedSub {
		t.Fatalf("held %q", got)
	}
}

// An album upgrade runs the same steps. Nothing moves a track's side file
// aside, so one that is there stays and a new one still comes, once.
func TestAlbumUpgradeBringsSideFilesOnce(t *testing.T) {
	st, dlID, copies := importer.AlbumUpgradeWorld(t, "01 - Dawn.flac", "02 - Glass River.flac", "03 - Night Train.flac")
	if len(copies) != 3 {
		t.Fatalf("setup: %+v", copies)
	}
	watchSubtitles(t, st)
	if _, err := importer.SaveSideFiles(context.Background(), st, importer.SideFiles{On: true, Types: []string{"lrc"}}, domain.System); err != nil {
		t.Fatal(err)
	}
	lyrics := func(track string) string { return strings.TrimSuffix(track, filepath.Ext(track)) + ".lrc" }
	for _, c := range copies {
		writeSub(t, lyrics(c.Video), "[00:01.00]New words\n")
	}
	writeSub(t, lyrics(copies[0].Target), "[00:01.00]My words\n")
	var logged bytes.Buffer
	out := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(out)
	imp, err := (&importer.Importer{Store: st}).Import(context.Background(), dlID, false, domain.System)
	if err != nil || imp.State != "done" {
		t.Fatalf("import %+v %v", imp, err)
	}
	for _, c := range copies {
		var state string
		if err := st.Read().QueryRow("SELECT state FROM files WHERE id = ?", c.OldID).Scan(&state); err != nil || state != "replaced" {
			t.Fatalf("setup: the old track is %q (%v)", state, err)
		}
	}
	wantSub(t, lyrics(copies[0].Target), "[00:01.00]My words\n")
	wantSub(t, lyrics(copies[1].Target), "[00:01.00]New words\n")
	wantSub(t, lyrics(copies[2].Target), "[00:01.00]New words\n")
	paths, err := filepath.Glob(filepath.Join(filepath.Dir(copies[0].Target), "*.lrc"))
	if err != nil || len(paths) != 3 {
		t.Fatalf("lyrics %v %v", paths, err)
	}
	if n := strings.Count(logged.String(), "brought in"); n != 1 {
		t.Fatalf("logged %d lines:\n%s", n, logged.String())
	}
}

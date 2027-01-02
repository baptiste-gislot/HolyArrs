package importer

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// loneRun is a finished download of one file under a release name. The show
// has episodes 1 to 4, running numbers 13 to 16, all grabbed. show and own are
// the minutes of the show and of each episode, 0 when not known.
func loneRun(t *testing.T, release, file string, data []byte, show int, own ...int) showWorld {
	t.Helper()
	w := showSetup(t, []int{1, 2, 3, 4}, file)
	mapExec(t, w.s, "UPDATE releases SET name = ?", release)
	mapExec(t, w.s, "UPDATE titles SET runtime_minutes = ?", show)
	mapExec(t, w.s, "UPDATE items SET numbers = json_set(numbers, '$.absolute', 12 + json_extract(numbers, '$.episode'))")
	for i, m := range own {
		if m > 0 {
			mapExec(t, w.s, "UPDATE items SET runtime = ? WHERE id = (SELECT item_id FROM slots WHERE id = ?)", m, w.slots[i+1])
		}
	}
	if err := os.WriteFile(filepath.Join(w.dl, packName, filepath.FromSlash(file)), data, 0o600); err != nil {
		t.Fatal(err)
	}
	loneSize(t, w, file, len(data))
	return w
}

// loneSize sets the size the Downloader lists for the file.
func loneSize(t *testing.T, w showWorld, file string, size int) {
	t.Helper()
	mapExec(t, w.s, "UPDATE downloads SET files_seen = ?", fmt.Sprintf(`[{"name":"%s/%s","size":%d}]`, packName, file, size))
}

func loneImport(t *testing.T, w showWorld) *mediafiles.Import {
	t.Helper()
	imp, err := (&Importer{Store: w.s}).Import(context.Background(), w.dlID, false, domain.System)
	if err != nil {
		t.Fatal(err)
	}
	return imp
}

// loneFilled says which episodes have a file.
func loneFilled(t *testing.T, w showWorld) (out []int) {
	t.Helper()
	for n := 1; n <= 4; n++ {
		if w.slot(t, n).FileID != nil {
			out = append(out, n)
		}
	}
	return out
}

// One video under a release that names three or more episodes holds them only
// when it plays long enough, or its own name says so (#3822).
func TestShowImportOfLoneVideoUnderARun(t *testing.T) {
	const four = "Copper Valley S01E01-E04 1080p WEB"
	all, three, two := []int{1, 2, 3, 4}, []int{1, 2, 3}, []int{1, 2}
	for _, c := range []struct {
		why, release, file string
		lasts, show        int
		own                []int
		want               []int
	}{
		{"running numbers", "Copper Valley - 13-16", "video.mp4", 20, 20, nil, nil},
		{"its own number, running", "Copper Valley - 13-16", "13.mp4", 20, 20, nil, nil},
		{"its own number, in the season", four, "03.mp4", 20, 20, nil, nil},
		{"no second E, short", "Copper Valley S01E01-04", "video.mp4", 20, 20, nil, nil},
		{"no second E, long", "Copper Valley S01E01-04", "video.mp4", 80, 20, nil, all},
		{"the show's time", four, "video.mp4", 80, 20, nil, all},
		{"a mini-series, the episodes' own times", four, "video.mp4", 80, 0, []int{20, 20, 20, 20}, all},
		{"a finale of short parts in a long show", "Copper Valley S01E01-E03", "video.mp4", 55, 45, []int{20, 20, 20}, three},
		{"the show's time for those without", "Copper Valley S01E01-E03", "video.mp4", 90, 20, []int{60}, three},
		{"too short for the first one's own time", "Copper Valley S01E01-E03", "video.mp4", 60, 20, []int{60}, nil},
		{"one time not known", "Copper Valley S01E01-E03", "video.mp4", 90, 0, []int{60}, nil},
		{"no time known", four, "video.mp4", 80, 0, nil, nil},
		{"no length in the file", "Copper Valley S01E01-E04", "video.wmv", 0, 20, nil, nil},
		{"cartoon parts with their own times", "Copper Valley S01E01-E03", "video.mp4", 23, 22, []int{7, 7, 7}, three},
		{"cartoon parts that each have the whole time", "Copper Valley S01E01-E03", "video.mp4", 23, 22, []int{22, 22, 22}, nil},
		{"two episodes", "Copper Valley S01E01-E02", "video.mp4", 20, 20, nil, two},
		{"two episodes, no time known", "Copper Valley S01E01E02", "video.wmv", 0, 0, nil, two},
		{"one past the season's end", "Copper Valley S01E03-E05", "video.mp4", 30, 20, nil, nil},
		{"its own name gives them", four, "Copper Valley S01E01-E03.mp4", 20, 20, nil, three},
		{"a folder that seems to name one", four, "Part 2/video.mp4", 20, 20, nil, nil},
	} {
		data := []byte("no video header here")
		if c.lasts > 0 {
			data = mp4Lasting(c.lasts * 60)
		}
		w := loneRun(t, c.release, c.file, data, c.show, c.own...)
		imp := loneImport(t, w)
		if got := loneFilled(t, w); !slices.Equal(got, c.want) {
			t.Errorf("%s: filled %v, want %v: %+v", c.why, got, c.want, imp.Plan)
		}
		if c.want != nil {
			continue
		}
		// A person decides, and the download is kept until then.
		if sl := w.slot(t, 3); sl.State != mediafiles.SlotNeedsADecision || !strings.Contains(deref(sl.LastReason), "match the files by hand") {
			t.Errorf("%s: %s, %s", c.why, sl.State, deref(sl.LastReason))
		}
		if left := unmatchedFiles(imp.Plan); !slices.Equal(left, []string{path.Base(c.file)}) || lastWhy(imp) != "the file name gives no episode numbers; left alone" {
			t.Errorf("%s: left %v, %s", c.why, left, lastWhy(imp))
		}
	}
}

// padLone makes the file mb megabytes large, with the size check on, as an
// install has it unless it is turned off. An MP4's pictures take up the rest.
func padLone(t *testing.T, w showWorld, file string, data []byte, mb int) {
	t.Helper()
	size := mb << 20
	if path.Ext(file) == ".mp4" {
		data = append(binary.BigEndian.AppendUint32(slices.Clone(data), uint32(size-len(data))), "mdat"...)
	}
	at := filepath.Join(w.dl, packName, filepath.FromSlash(file))
	if err := os.WriteFile(at, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(at, int64(size)); err != nil {
		t.Fatal(err)
	}
	loneSize(t, w, file, size)
	mapExec(t, w.s, "DELETE FROM settings WHERE key = 'import_size_floors'")
}

// The main cases with the settings of a new install: a video far too small for
// the episodes is refused as a likely fake before its length is asked.
func TestShowImportOfLoneVideoUnderARunWithTheSizeCheck(t *testing.T) {
	fakeDisk(t, 10<<30)
	const four, three = "Copper Valley S01E01-E04 1080p WEB", "Copper Valley S01E01-E03"
	each := []int{20, 20, 20, 20}
	for _, c := range []struct {
		why, release, file string
		mb, lasts, show    int
		own, want          []int
		state              mediafiles.SlotState // of episode 3, when nothing is filled
		says               string
	}{
		{"far too small", four, "video.mp4", 60, 20, 20, each, nil, mediafiles.SlotRejected, "likely a fake"},
		{"too short", four, "video.mp4", 100, 20, 20, each, nil, mediafiles.SlotNeedsADecision, "match the files by hand"},
		{"long enough", four, "video.mp4", 100, 80, 20, each, []int{1, 2, 3, 4}, "", ""},
		{"no second E", "Copper Valley S01E01-04", "video.mp4", 100, 80, 20, each, []int{1, 2, 3, 4}, "", ""},
		{"running numbers, its own number", "Copper Valley - 13-16", "13.mp4", 100, 20, 20, each, nil, mediafiles.SlotNeedsADecision, "match the files by hand"},
		{"a finale of short parts in a long show", three, "video.mp4", 100, 55, 45, each, []int{1, 2, 3}, "", ""},
		{"just under two episodes' length", three, "video.mp4", 100, 39, 20, each, nil, mediafiles.SlotNeedsADecision, "match the files by hand"},
		{"two episodes' length", three, "video.mp4", 100, 40, 20, each, []int{1, 2, 3}, "", ""},
		{"no time known", four, "video.mp4", 100, 80, 0, nil, nil, mediafiles.SlotNeedsADecision, "match the files by hand"},
		{"no length in a WMV", three, "video.wmv", 100, 0, 20, each, nil, mediafiles.SlotNeedsADecision, "match the files by hand"},
		{"no length in an MPG", four, "video.mpg", 100, 0, 20, each, nil, mediafiles.SlotNeedsADecision, "match the files by hand"},
		{"two episodes", "Copper Valley S01E01-E02", "video.mp4", 100, 20, 20, each, []int{1, 2}, "", ""},
		{"its own name gives them", four, "Copper Valley S01E01-E03.mp4", 100, 20, 20, each, []int{1, 2, 3}, "", ""},
	} {
		data := []byte("no video header here")
		if c.lasts > 0 {
			data = mp4Lasting(c.lasts * 60)
		}
		w := loneRun(t, c.release, c.file, data, c.show, c.own...)
		padLone(t, w, c.file, data, c.mb)
		imp := loneImport(t, w)
		if got := loneFilled(t, w); !slices.Equal(got, c.want) {
			t.Errorf("%s: filled %v, want %v: %+v", c.why, got, c.want, imp.Plan)
		}
		if sl := w.slot(t, 3); c.want == nil && (sl.State != c.state || !strings.Contains(deref(sl.LastReason), c.says)) {
			t.Errorf("%s: %s, %s", c.why, sl.State, deref(sl.LastReason))
		}
	}
}

// A short video in better quality does not take the place of the good copies
// of every episode its release names; one that holds them all does.
func TestLoneVideoUnderARunOverGoodCopies(t *testing.T) {
	fakeDisk(t, 10<<30)
	for _, c := range []struct {
		lasts    int
		replaced bool
	}{{20, false}, {80, true}} {
		const file = "video.mp4"
		data := mp4Lasting(c.lasts * 60)
		w := loneRun(t, "Copper Valley S01E01-E04 2160p WEB-DL H265-GRP", file, data, 20, 20, 20, 20, 20)
		padLone(t, w, file, data, 100)
		old := map[int]int64{}
		for n := 1; n <= 4; n++ {
			rel := fmt.Sprintf("%s/Season 1/%s", w.folder, ep(n))
			write(t, filepath.Join(w.lib, filepath.FromSlash(rel)), 4096)
			name := strings.TrimSuffix(ep(n), ".mkv")
			if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
				id, err := database.Insert(tx, "files", &mediafiles.File{SlotIDs: []int64{w.slots[n]}, VersionID: w.vID, RelativePath: rel, Size: 4096, AddedAt: time.Now().Add(-time.Hour),
					Quality: mediafiles.Quality{Resolution: 1080, Source: "web_dl"}, Languages: []string{}, MediaInfo: map[string]any{"step": "1080p web"}, ReleaseName: &name,
					Origin: "imported", PlacedBy: "hardlink", Role: "main", State: "present"}, domain.System)
				old[n] = id
				return err
			}); err != nil {
				t.Fatal(err)
			}
			mapExec(t, w.s, "UPDATE slots SET file_id = ? WHERE id = ?", old[n], w.slots[n])
		}
		imp := loneImport(t, w)
		for n := 1; n <= 4; n++ {
			sl := w.slot(t, n)
			if sl.FileID == nil || (*sl.FileID != old[n]) != c.replaced {
				t.Errorf("%d minutes, episode %d: file %v, had %d: %+v", c.lasts, n, sl.FileID, old[n], imp.Plan)
			}
			_, err := os.Stat(filepath.Join(w.lib, w.folder, "Season 1", ep(n)))
			if (err != nil) != c.replaced {
				t.Errorf("%d minutes, episode %d: the old copy on disk: %v", c.lasts, n, err)
			}
			if !c.replaced && sl.State != mediafiles.SlotNeedsADecision {
				t.Errorf("episode %d is %s, %s", n, sl.State, deref(sl.LastReason))
			}
		}
	}
}

// Episodes that are not waiting count too: the one that is still missing does
// not get a video of one episode's length, also when the release counts them by
// numbers the show does not have.
func TestShowImportOfLoneVideoUnderARunForOneEpisode(t *testing.T) {
	for _, c := range []struct {
		release     string
		lasts, show int
		own         []int
		want        []int
	}{
		{"Copper Valley S01E01-E04", 20, 0, []int{20, 20, 20, 20}, nil},
		{"Copper Valley S01E01-E04", 80, 0, []int{20, 20, 20, 20}, []int{1}},
		{"Copper Valley S02E01-E04", 20, 20, nil, nil},
		{"Copper Valley S02E01-E04", 80, 20, nil, []int{1}},
		{"Copper Valley S02E01-E04", 20, 0, []int{20, 20, 20, 20}, nil}, // the other three's time is not known
	} {
		w := loneRun(t, c.release, "video.mp4", mp4Lasting(c.lasts*60), c.show, c.own...)
		mapExec(t, w.s, "UPDATE downloads SET slot_ids = json_array(?)", w.slots[1])
		loneImport(t, w)
		if got := loneFilled(t, w); !slices.Equal(got, c.want) {
			t.Errorf("%s, %d minutes, show %d: filled %v", c.release, c.lasts, c.show, got)
		}
	}
}

// A plan alone, without an import, still says what the release names.
func TestPlanLoneVideoUnderARun(t *testing.T) {
	tgt := ShowTarget{Show: mediafiles.TitleRef{Name: "Copper Valley"}, Order: mediafiles.OrderAired, ReleaseName: "Copper Valley S01E01-E03"}
	for n := 1; n <= 3; n++ {
		tgt.Episodes = append(tgt.Episodes, Episode{Ref: mediafiles.EpisodeRef{ItemID: int64(n), Season: 1, Episode: n}, SlotID: int64(n), Wanted: true})
	}
	if s := PlanEpisodes([]Candidate{{Path: "/dl/video.mkv", Size: 1}}, tgt)[0]; len(s.TargetSlotIDs) != 3 {
		t.Errorf("%+v", s)
	}
}

// A video that is not here, or not in full, is tried again and measured then.
func TestShowImportOfLoneVideoUnderARunStillComing(t *testing.T) {
	const release, file = "Copper Valley S01E01-E04", "video.mp4"
	whole := mp4Lasting(80 * 60)
	for _, c := range []struct {
		why  string
		here []byte
		want string
	}{
		{"half copied", whole[:len(whole)/2], CopyingWhy},
		{"missing", nil, NotPresentYetWhy},
	} {
		w := loneRun(t, release, file, whole, 20)
		at := filepath.Join(w.dl, packName, file)
		if err := os.WriteFile(at, c.here, 0o600); err != nil {
			t.Fatal(err)
		}
		if c.here == nil {
			if err := os.Remove(at); err != nil {
				t.Fatal(err)
			}
		}
		// Long finished, so the wait for a file to appear is over.
		mapExec(t, w.s, "UPDATE downloads SET finished_at = '2026-01-01T00:00:00Z'")
		loneImport(t, w)
		for n := 1; n <= 4; n++ {
			if why := deref(w.slot(t, n).LastReason); why != c.want || !FilesPending(why) {
				t.Errorf("%s: episode %d: %q", c.why, n, why)
			}
		}
		// The rest arrives, and the next try places it.
		if err := os.WriteFile(at, whole, 0o600); err != nil {
			t.Fatal(err)
		}
		mapExec(t, w.s, "UPDATE slots SET state = 'downloading'")
		loneImport(t, w)
		if got := loneFilled(t, w); len(got) != 4 {
			t.Errorf("%s, then whole: filled %v", c.why, got)
		}
	}
}

// A video that stops early is looked for again, as before, not left to a person.
func TestShowImportOfLoneVideoUnderARunCutOff(t *testing.T) {
	whole := mp4Lasting(80 * 60)
	w := loneRun(t, "Copper Valley S01E01-E04", "video.mp4", whole[:len(whole)-20], 20)
	loneImport(t, w)
	for n := 1; n <= 4; n++ {
		if sl := w.slot(t, n); sl.State != mediafiles.SlotRejected {
			t.Errorf("episode %d: %s, %s", n, sl.State, deref(sl.LastReason))
		}
	}
}

// Other episodes that are searched for join a release a person picked only
// when the video is long enough to hold them.
func TestAlsoWantedLoneVideoUnderARun(t *testing.T) {
	for _, c := range []struct {
		lasts  int
		filled int
		second mediafiles.SlotState
	}{{20, 0, mediafiles.SlotWanted}, {80, 4, mediafiles.SlotBetterWanted}} {
		w := loneRun(t, "Copper Valley S01E01-E04", "video.mp4", mp4Lasting(c.lasts*60), 20)
		chosenByHand(t, w)
		mapExec(t, w.s, "UPDATE downloads SET slot_ids = json_array(?)", w.slots[1])
		mapExec(t, w.s, "UPDATE slots SET state = 'wanted', active_download_id = NULL WHERE id != ?", w.slots[1])
		loneImport(t, w)
		if got := loneFilled(t, w); len(got) != c.filled {
			t.Errorf("%d minutes: filled %v", c.lasts, got)
		}
		if sl := w.slot(t, 2); sl.State != c.second {
			t.Errorf("%d minutes: episode 2 is %s, %s", c.lasts, sl.State, deref(sl.LastReason))
		}
	}
}

// The same from a RAR and a zip, unpacked where HolyArrs puts them.
func TestShowImportOfLoneVideoUnderARunFromAnArchive(t *testing.T) {
	fakeDisk(t, 10<<30)
	for _, lasts := range []int{20, 80} {
		video := mp4Lasting(lasts * 60)
		var zipped bytes.Buffer
		zw := zip.NewWriter(&zipped)
		f, err := zw.Create("video.mp4")
		if err == nil {
			_, err = f.Write(video)
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string][]byte{
			"cv.rar": rar4("video.mp4", video, len(video), false, false, false, false),
			"cv.zip": zipped.Bytes(),
		} {
			w := loneRun(t, "Copper Valley S01E01-E04", name, data, 20)
			imp := loneImport(t, w)
			if got := loneFilled(t, w); len(got) != 4*(lasts/80) {
				t.Errorf("%s of %d minutes: filled %v: %+v", name, lasts, got, imp.Plan)
			}
			if !slices.ContainsFunc(imp.Plan, func(s mediafiles.PlanStep) bool {
				return strings.HasSuffix(filepath.ToSlash(s.SourceFile), "/set0/video.mp4")
			}) {
				t.Errorf("%s: unpacked elsewhere: %+v", name, imp.Plan)
			}
		}
	}
}

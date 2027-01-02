package importer

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

func TestWatchPass(t *testing.T) {
	w := showSetup(t, []int{2})
	ctx := context.Background()
	drop := t.TempDir()
	old := time.Now().Add(-time.Hour)
	for _, n := range []int{1, 2, 3} {
		p := filepath.Join(drop, "pack", ep(n))
		write(t, p, 2048)
		if n != 3 {
			_ = os.Chtimes(p, old, old)
		}
	}
	sample := filepath.Join(drop, "pack", "Sample", "sample-"+ep(4))
	write(t, sample, 10)
	_ = os.Chtimes(sample, old, old)
	im := &Importer{Store: w.s}
	if err := im.WatchPass(ctx); err != nil { // nothing watched yet
		t.Fatal(err)
	}
	if _, err := SaveWatchFolders(ctx, w.s, []string{drop}, domain.System); err != nil {
		t.Fatal(err)
	}
	if ps, err := im.ByHandPlaces(ctx); err != nil || len(ps.Watch) != 1 {
		t.Fatalf("places %+v %v", ps, err)
	}
	if err := im.WatchPass(ctx); err != nil {
		t.Fatal(err)
	}
	gone := func(n int) bool { _, err := os.Stat(filepath.Join(drop, "pack", ep(n))); return os.IsNotExist(err) }
	if !gone(1) {
		t.Fatal("ep1 matched an empty Slot and should have moved in")
	}
	if gone(2) || gone(3) {
		t.Fatal("a filled Slot and a file still being copied stay")
	}
	if _, err := os.Stat(sample); err != nil {
		t.Fatal("samples stay")
	}
	// Once settled, the copied-in file goes on a later pass.
	_ = os.Chtimes(filepath.Join(drop, "pack", ep(3)), old, old)
	if err := im.WatchPass(ctx); err != nil {
		t.Fatal(err)
	}
	if !gone(3) || gone(2) {
		t.Fatal("ep3 moves in after it settles; ep2 still stays")
	}
}

func TestSaveWatchFoldersRefusesBad(t *testing.T) {
	w := showSetup(t, nil)
	if _, err := SaveWatchFolders(context.Background(), w.s, []string{"relative"}, domain.System); err == nil {
		t.Fatal("relative path saved")
	}
}

// A watched folder that is also a Downloader's folder may hold files still
// seeding: they are copied in and left where they are.
func TestWatchPassCopiesFromDownloaderFolder(t *testing.T) {
	w := showSetup(t, nil)
	ctx := context.Background()
	drop := t.TempDir()
	p := filepath.Join(drop, "pack", ep(1))
	write(t, p, 2048)
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(p, old, old)
	im := &Importer{Store: w.s, SavePath: drop}
	if _, err := SaveWatchFolders(ctx, w.s, []string{drop}, domain.System); err != nil {
		t.Fatal(err)
	}
	if err := im.WatchPass(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal("a file in a Downloader's folder was moved away")
	}
	var n int
	if err := w.s.Read().QueryRowContext(ctx, "SELECT COUNT(*) FROM files").Scan(&n); err != nil || n == 0 {
		t.Fatalf("not imported: %d %v", n, err)
	}
}

// A watched folder leaves a trailer or a very short clip, and takes the real
// episode or movie beside it.
func TestWatchPassLeavesTrailersAndClips(t *testing.T) {
	ctx := context.Background()
	old := time.Now().Add(-time.Hour)
	pass := func(t *testing.T, s *database.Store, drop string, files map[string]int) {
		t.Helper()
		for name, secs := range files {
			p := filepath.Join(drop, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, mp4Lasting(secs), 0o600); err != nil {
				t.Fatal(err)
			}
			_ = os.Chtimes(p, old, old)
		}
		if _, err := SaveWatchFolders(ctx, s, []string{drop}, domain.System); err != nil {
			t.Fatal(err)
		}
		if err := (&Importer{Store: s}).WatchPass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	there := func(p string) bool { _, err := os.Stat(p); return err == nil }
	runtime := func(t *testing.T, s *database.Store) {
		t.Helper()
		setFake(t, s, "import_size_floors", "true")
		if err := s.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec("UPDATE items SET runtime = 45")
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("episode", func(t *testing.T) {
		w := showSetup(t, nil)
		runtime(t, w.s)
		drop := t.TempDir()
		const trailer = "Copper.Valley.S01E01.Trailer.1080p.WEB.mp4"
		const clip = "Copper.Valley.S01E02.1080p.WEB.mp4"
		const film = "Copper.Valley.S01E01.1080p.WEB.mp4"
		pass(t, w.s, drop, map[string]int{trailer: 900, clip: 60, film: 2700})
		if !there(filepath.Join(drop, trailer)) || !there(filepath.Join(drop, clip)) || there(filepath.Join(drop, film)) {
			t.Fatalf("trailer there %v, clip there %v, episode there %v", there(filepath.Join(drop, trailer)), there(filepath.Join(drop, clip)), there(filepath.Join(drop, film)))
		}
		if w.slot(t, 1).FileID == nil || w.slot(t, 2).FileID != nil {
			t.Error("want S01E01 filled and S01E02 empty")
		}
		// With the checks off the clip comes in; a person may pick any file.
		setFake(t, w.s, "import_size_floors", "false")
		if err := (&Importer{Store: w.s}).WatchPass(ctx); err != nil {
			t.Fatal(err)
		}
		if there(filepath.Join(drop, clip)) || !there(filepath.Join(drop, trailer)) {
			t.Error("want the clip in and the trailer left")
		}
		// The scan says why it was left, and it can still be picked.
		scan, err := (&Importer{Store: w.s}).ScanByHand(ctx, drop)
		if err != nil || len(scan.Files) != 1 || scan.Files[0].Note != BonusNote {
			t.Fatalf("scan: %v %+v", err, scan.Files)
		}
		res, err := (&Importer{Store: w.s}).ImportByHand(ctx, []ByHandItem{{Path: filepath.Join(drop, trailer), SlotID: w.slots[3]}}, domain.System)
		if err != nil || res[0].Outcome != "placed" {
			t.Fatalf("by hand: %v %+v", err, res)
		}
	})
	// Each alone, so the film does not fill the Slot first.
	for what, c := range map[string]struct {
		file string
		secs int
	}{
		"movie trailer": {"Dune.Part.Two.2024.Trailer.2160p.WEB.mp4", 900},
		"movie clip":    {"Dune.Part.Two.2024.720p.WEB.mp4", 90},
		"movie":         {"Dune.Part.Two.2024.1080p.WEB.mp4", 2700},
	} {
		t.Run(what, func(t *testing.T) {
			w := setup(t)
			runtime(t, w.s)
			if err := w.s.Write(ctx, func(tx *sql.Tx) error {
				_, err := tx.Exec("UPDATE slots SET state = 'wanted'")
				return err
			}); err != nil {
				t.Fatal(err)
			}
			drop := t.TempDir()
			pass(t, w.s, drop, map[string]int{c.file: c.secs})
			if left := there(filepath.Join(drop, c.file)); left != (what != "movie") {
				t.Errorf("left %v", left)
			}
		})
	}
	t.Run("a title with such a word", func(t *testing.T) {
		w := showSetup(t, nil)
		if err := w.s.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec("UPDATE titles SET name = 'Trailer Park Boys', sort_name = 'trailer park boys'")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		drop := t.TempDir()
		pass(t, w.s, drop, map[string]int{"Trailer.Park.Boys.S01E01.1080p.WEB.mp4": 2700, "Trailer.Park.Boys.S01E02.Trailer.1080p.WEB.mp4": 150})
		if w.slot(t, 1).FileID == nil || w.slot(t, 2).FileID != nil {
			t.Error("want the episode in and its trailer left")
		}
	})
}

// An episode with no name of its own may be called by such a word, so only
// the length decides; with no known runtime only the shortest clips stay.
func TestWatchPassUnnamedEpisodeAndUnknownRuntime(t *testing.T) {
	ctx := context.Background()
	old := time.Now().Add(-time.Hour)
	for what, name := range map[string]string{"no name": "NULL", "stand-in": "'Episode 1'"} {
		t.Run(what, func(t *testing.T) {
			w := showSetup(t, nil)
			setFake(t, w.s, "import_size_floors", "true")
			if err := w.s.Write(ctx, func(tx *sql.Tx) error {
				_, err := tx.Exec("UPDATE items SET name = " + name + ", runtime = NULL")
				return err
			}); err != nil {
				t.Fatal(err)
			}
			drop := t.TempDir()
			const word = "Copper.Valley.S01E01.The.Interview.1080p.WEB.mp4"
			const clip = "Copper.Valley.S01E02.1080p.WEB.mp4"
			for f, secs := range map[string]int{word: 60, clip: 10} {
				p := filepath.Join(drop, f)
				if err := os.WriteFile(p, mp4Lasting(secs), 0o600); err != nil {
					t.Fatal(err)
				}
				_ = os.Chtimes(p, old, old)
			}
			if _, err := SaveWatchFolders(ctx, w.s, []string{drop}, domain.System); err != nil {
				t.Fatal(err)
			}
			if err := (&Importer{Store: w.s}).WatchPass(ctx); err != nil {
				t.Fatal(err)
			}
			if w.slot(t, 1).FileID == nil || w.slot(t, 2).FileID != nil {
				t.Error("want S01E01 filled and the 10 second clip left")
			}
		})
	}
}

// Which episodes the words judge, and what is still taken.
func TestWatchPassBonusWordsByEpisode(t *testing.T) {
	ctx := context.Background()
	old := time.Now().Add(-time.Hour)
	for what, c := range map[string]struct {
		set, file string
		secs      int
		taken     bool
	}{
		"special, no running time":        {"UPDATE items SET numbers = json_set(numbers, '$.season', 0)", "Copper.Valley.S00E01.Deleted.Scenes.mp4", 400, true},
		"unnamed, running time known":     {"UPDATE items SET name = NULL, runtime = 45", "Copper.Valley.S01E01.Trailer.mp4", 900, false},
		"stand-in, running time known":    {"UPDATE items SET name = 'Episode 1', runtime = 45", "Copper.Valley.S01E01.Featurette.mp4", 900, false},
		"only the show's running time":    {"UPDATE titles SET runtime_minutes = 45", "Copper.Valley.S01E01.1080p.x264-EXTRA.mp4", 2700, true},
		"behind the scenes":               {"UPDATE items SET runtime = 45", "Copper.Valley.S01E01.Behind.the.Scenes.mp4", 900, false},
		"teaser":                          {"UPDATE items SET runtime = 45", "Copper.Valley.S01E01.Teaser.mp4", 900, false},
		"trailers":                        {"UPDATE items SET runtime = 45", "Copper.Valley.S01E01.Trailers.mp4", 900, false},
		"episode named Behind the Scenes": {"UPDATE items SET name = 'Behind the Scenes'", "Copper.Valley.S01E01.Behind.the.Scenes.mp4", 900, true},
		"episode named The Teaser":        {"UPDATE items SET name = 'The Teaser'", "Copper.Valley.S01E01.The.Teaser.mp4", 900, true},
		"show named Trailers":             {"UPDATE titles SET name = 'Trailers', sort_name = 'trailers'", "Trailers.S01E01.mp4", 900, true},
	} {
		t.Run(what, func(t *testing.T) {
			w := showSetup(t, nil)
			if err := w.s.Write(ctx, func(tx *sql.Tx) error {
				_, err := tx.Exec(c.set)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			drop := t.TempDir()
			p := filepath.Join(drop, c.file)
			if err := os.WriteFile(p, mp4Lasting(c.secs), 0o600); err != nil {
				t.Fatal(err)
			}
			_ = os.Chtimes(p, old, old)
			if _, err := SaveWatchFolders(ctx, w.s, []string{drop}, domain.System); err != nil {
				t.Fatal(err)
			}
			if err := (&Importer{Store: w.s}).WatchPass(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(p); os.IsNotExist(err) != c.taken {
				t.Errorf("taken %v, want %v", !c.taken, c.taken)
			}
		})
	}
}

// A file left for its name is looked at again: its running time may arrive.
func TestWatchPassTakesItWhenTheRunningTimeArrives(t *testing.T) {
	ctx := context.Background()
	old := time.Now().Add(-time.Hour)
	w := showSetup(t, nil)
	drop := t.TempDir()
	p := filepath.Join(drop, "Copper.Valley.S01E01.1080p.x264-EXTRA.mp4")
	if err := os.WriteFile(p, mp4Lasting(2700), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(p, old, old)
	if _, err := SaveWatchFolders(ctx, w.s, []string{drop}, domain.System); err != nil {
		t.Fatal(err)
	}
	im := &Importer{Store: w.s}
	if err := im.WatchPass(ctx); err != nil {
		t.Fatal(err)
	}
	if w.slot(t, 1).FileID != nil {
		t.Fatal("no running time yet: want it left")
	}
	if err := w.s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE items SET runtime = 45")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := im.WatchPass(ctx); err != nil {
		t.Fatal(err)
	}
	if w.slot(t, 1).FileID == nil {
		t.Error("want it in once the running time is known")
	}
}

// A video that plays about as long as its episode or movie is taken, whatever
// word its name carries.
func TestWatchPassTakesAFullLengthVideoWithSuchAWord(t *testing.T) {
	ctx := context.Background()
	old := time.Now().Add(-time.Hour)
	for what, c := range map[string]struct {
		file  string
		secs  int
		taken bool
	}{
		"release group":    {"Copper.Valley.S01E01.1080p.BluRay.x264-EXTRA.mp4", 2700, true},
		"interview":        {"Copper.Valley.S01E01.Guest.Interview.720p.WEB.mp4", 2640, true},
		"with the adverts": {"Copper.Valley.S01E01.Guest.Interview.720p.WEB.mp4", 1800, true},
		"long featurette":  {"Copper.Valley.S01E01.Featurette.720p.WEB.mp4", 1500, false},
	} {
		t.Run(what, func(t *testing.T) {
			w := showSetup(t, nil)
			if err := w.s.Write(ctx, func(tx *sql.Tx) error {
				_, err := tx.Exec("UPDATE items SET runtime = 45")
				return err
			}); err != nil {
				t.Fatal(err)
			}
			drop := t.TempDir()
			p := filepath.Join(drop, c.file)
			if err := os.WriteFile(p, mp4Lasting(c.secs), 0o600); err != nil {
				t.Fatal(err)
			}
			_ = os.Chtimes(p, old, old)
			if _, err := SaveWatchFolders(ctx, w.s, []string{drop}, domain.System); err != nil {
				t.Fatal(err)
			}
			if err := (&Importer{Store: w.s}).WatchPass(ctx); err != nil {
				t.Fatal(err)
			}
			if got := w.slot(t, 1).FileID != nil; got != c.taken {
				t.Errorf("taken %v, want %v", got, c.taken)
			}
		})
	}
}

// A big file with such a word waits for a person in a watched folder while its
// length and a running time cannot be compared, whatever its size (#3785).
func TestWatchPassLeavesBigVideoItCannotCompare(t *testing.T) {
	ctx := context.Background()
	old := time.Now().Add(-time.Hour)
	for what, c := range map[string]struct {
		file    string
		secs    int // 0: no length in it
		runtime string
	}{
		"no length":                  {"Copper.Valley.S01E01.Interview.1080p.WEB.wmv", 0, "45"},
		"no length, no running time": {"Copper.Valley.S01E01.Interview.1080p.WEB.wmv", 0, "NULL"},
		"short, no running time":     {"Copper.Valley.S01E01.Trailer.2160p.WEB-DL.mp4", 150, "NULL"},
		"long, no running time":      {"Copper.Valley.S01E01.Interview.1080p.WEB.mp4", 2700, "NULL"},
		"group, no running time":     {"Copper.Valley.S01E01.1080p.WEB.H264-EXTRA.mp4", 2700, "NULL"},
	} {
		t.Run(what, func(t *testing.T) {
			w := showSetup(t, nil)
			if err := w.s.Write(ctx, func(tx *sql.Tx) error {
				_, err := tx.Exec("UPDATE items SET runtime = " + c.runtime)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			drop := t.TempDir()
			p := filepath.Join(drop, c.file)
			b := []byte("w")
			if c.secs > 0 {
				b = append(mp4Lasting(c.secs), "\x0b\xeb\xc2\x00mdat"...) // 200 MB of pictures
			}
			if err := os.WriteFile(p, b, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(p, int64(len(b))+200_000_000-8); err != nil {
				t.Fatal(err)
			}
			_ = os.Chtimes(p, old, old)
			if info, _ := mediafiles.Inspect(p); int(info.Duration.Seconds()) != c.secs {
				t.Fatalf("the test file plays %v", info.Duration)
			}
			if _, err := SaveWatchFolders(ctx, w.s, []string{drop}, domain.System); err != nil {
				t.Fatal(err)
			}
			if err := (&Importer{Store: w.s}).WatchPass(ctx); err != nil {
				t.Fatal(err)
			}
			if w.slot(t, 1).FileID != nil {
				t.Error("imported without a person looking")
			}
		})
	}
}

func TestBonusName(t *testing.T) {
	names := []string{"Extras", "Trailer Park Boys", "The Interview", "Deleted"}
	for name, want := range map[string]bool{
		"Extras.S01E01.1080p":               false,
		"Extras - 1x01":                     false,
		"Extras.S01E01.Extras.1080p":        true,
		"Trailer.Park.Boys.S01E01":          false,
		"Trailer.Park.Boys.S01E01-trailer":  true,
		"The.Interview.2014.1080p":          false,
		"The.Interview.2014.Interview":      true,
		"Copper.Valley.S01E03.Deleted.720p": false,
		"Copper.Valley.S01E03.Featurette":   true,
		"Copper.Valley (2025)-trailer":      true,
	} {
		if got := bonusName("/in/"+name+".mkv", slices.Clone(names)); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

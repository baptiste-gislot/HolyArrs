package library

import (
	"context"
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// A trailer in a movie's folder is never linked as the movie by a scan,
// also when release details follow the word (#3785).
func TestRescanLeavesMovieTrailer(t *testing.T) {
	svc, s, id, rel := movieWithFoundCopy(t, "")
	dir := versionsOf(t, s, id)[0].FolderName
	var lib string
	if err := s.Read().QueryRow("SELECT path FROM library_folders").Scan(&lib); err != nil {
		t.Fatal(err)
	}
	trailer := dir + "/Dune.Part.Two.2024.Trailer.1080p.WEB.H264-GRP.mkv"
	if err := os.Rename(filepath.Join(lib, filepath.FromSlash(rel)), filepath.Join(lib, filepath.FromSlash(trailer))); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Rescan(context.Background(), domain.System); err != nil {
		t.Fatal(err)
	}
	if sl, _ := linkedCopy(t, s, id, trailer); sl.FileID != nil {
		t.Fatal("the trailer was linked as the movie")
	}
	// The movie beside it is linked.
	writeFile(t, filepath.Join(lib, filepath.FromSlash(rel)), "the movie")
	if _, err := svc.Rescan(context.Background(), domain.System); err != nil {
		t.Fatal(err)
	}
	if sl, origin := linkedCopy(t, s, id, rel); sl.FileID == nil || origin != "adopted" {
		t.Fatalf("movie not linked: slot %+v, origin %q", sl, origin)
	}
}

// A movie is linked with such a word when it plays in full, or when that cannot
// be told and it is too big to be a clip.
func TestRescanLinksFullMovieNamedLikeABonus(t *testing.T) {
	for name, make := range map[string]func(t *testing.T, path string){
		"Dune.Part.Two.2024.Incl.Deleted.Scenes.1080p.wmv": func(t *testing.T, p string) {
			writeFile(t, p, "w")
			if err := os.Truncate(p, mediafiles.SampleBelow); err != nil {
				t.Fatal(err)
			}
		},
		"Dune.Part.Two.2024.Incl.Deleted.Scenes.1080p.mp4": func(t *testing.T, p string) {
			writeFile(t, p, movieMP4(160*60, 0))
		},
	} {
		t.Run(filepath.Ext(name), func(t *testing.T) {
			svc, s, id, rel := movieWithFoundCopy(t, "")
			var lib string
			if err := s.Read().QueryRow("SELECT path FROM library_folders").Scan(&lib); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(lib, filepath.FromSlash(rel))); err != nil {
				t.Fatal(err)
			}
			full := versionsOf(t, s, id)[0].FolderName + "/" + name
			make(t, filepath.Join(lib, filepath.FromSlash(full)))
			if _, err := svc.Rescan(context.Background(), domain.System); err != nil {
				t.Fatal(err)
			}
			if sl, _ := linkedCopy(t, s, id, full); sl.FileID == nil {
				t.Fatal("the movie was left out for its name")
			}
		})
	}
}

// A short file is never the movie, however big, when no running time is known;
// a short film is.
func TestRescanJudgesMovieByLengthWithoutRunningTime(t *testing.T) {
	for name, c := range map[string]struct {
		secs  int
		size  int64
		taken bool
	}{
		"Dune.Part.Two.2024.Trailer.2160p.WEB-DL.mp4": {150, 200_000_000, false},
		"Dune.Part.Two.2024.Bonus.1080p.WEB-DL.mp4":   {420, 40_000_000, true},
	} {
		t.Run(name, func(t *testing.T) {
			svc, s, id, rel := movieWithFoundCopy(t, "")
			if err := s.Write(context.Background(), func(tx *sql.Tx) error {
				_, err := tx.Exec("UPDATE items SET runtime = NULL")
				if err == nil {
					_, err = tx.Exec("UPDATE titles SET runtime_minutes = 0")
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			var lib string
			if err := s.Read().QueryRow("SELECT path FROM library_folders").Scan(&lib); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(lib, filepath.FromSlash(rel))); err != nil {
				t.Fatal(err)
			}
			full := versionsOf(t, s, id)[0].FolderName + "/" + name
			p := filepath.Join(lib, filepath.FromSlash(full))
			b := movieMP4(c.secs, c.size)
			writeFile(t, p, b)
			if err := os.Truncate(p, int64(len(b))-8+c.size); err != nil {
				t.Fatal(err)
			}
			if info, _ := mediafiles.Inspect(p); int(info.Duration.Seconds()) != c.secs {
				t.Fatalf("the test file plays %v", info.Duration)
			}
			if _, err := svc.Rescan(context.Background(), domain.System); err != nil {
				t.Fatal(err)
			}
			if sl, _ := linkedCopy(t, s, id, full); (sl.FileID != nil) != c.taken {
				t.Fatalf("taken %v, want %v", !c.taken, c.taken)
			}
		})
	}
}

// movieMP4 is an MP4 whose header says it plays secs; with a size, the start
// of that many bytes of pictures follows.
func movieMP4(secs int, size int64) string {
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[12:16], 1000)
	binary.BigEndian.PutUint32(mvhd[16:20], uint32(secs*1000))
	box := func(kind string, b []byte) []byte {
		return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(b)+8)), kind...), b...)
	}
	out := append(box("ftyp", []byte("isom\x00\x00\x00\x00isom")), box("moov", box("mvhd", mvhd))...)
	if size > 0 {
		out = append(binary.BigEndian.AppendUint32(out, uint32(size)), "mdat"...)
	}
	return string(out)
}

// The "extra" of a scan, given for a word in a name, takes no protection away:
// only a name that says extra by itself does.
func TestExtraByScanKeepsItsGuards(t *testing.T) {
	note := func(path string) mediafiles.VersionHold {
		return mediafiles.VersionHold{Folder: "Heat (1995)", Notes: []mediafiles.VersionNote{{Path: "Heat (1995)/" + path, Reason: "extra"}}}
	}
	if !holdsFiles(note("Heat.1995.Deleted.Scenes.1080p.mkv")) || holdsFiles(note("Heat (1995)-trailer.mkv")) {
		t.Fatal("holdsFiles")
	}
	s := open(t)
	lf := mediafiles.LibraryFolder{Path: t.TempDir()}
	reason := "extra"
	for path, waits := range map[string]bool{"Heat (1995)/Heat.1995.Deleted.Scenes.1080p.mkv": true, "Heat (1995)/Heat (1995)-trailer.mkv": false} {
		err := outOfSight(context.Background(), s.Read(), lf, mediafiles.File{RelativePath: path, State: "present", LeftoverReason: &reason}, now)
		if (err != nil) != waits {
			t.Errorf("%s: %v", path, err)
		}
	}
}

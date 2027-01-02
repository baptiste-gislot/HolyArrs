//go:build !windows

package importer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// A packed download through a path pair that places links is unpacked into a
// folder that goes after the import, so its files are never linked (#3789).
func TestUnpackedFilesAreNeverLinked(t *testing.T) {
	for _, mayMove := range []bool{true, false} {
		t.Run(fmt.Sprint("may move ", mayMove), func(t *testing.T) {
			w := showSetup(t, []int{1, 2})
			zipDownload(t, w.s, w.dl, w.dlID, ep(1), ep(2))
			if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
				_, err := tx.Exec("UPDATE downloaders SET path_map = ?", linkPair(w.dl))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			im := &Importer{Store: w.s, SavePath: w.dl, MayMove: func(domain.Downloader) bool { return mayMove }}
			imp, err := im.Import(context.Background(), w.dlID, false, domain.System)
			if err != nil || imp.State != "done" {
				t.Fatalf("%v %+v", err, imp)
			}
			placed := 0
			for i, r := range imp.Result {
				if r.Outcome != "placed" {
					continue
				}
				placed++
				fi, err := os.Lstat(imp.Plan[i].TargetPath)
				if err != nil || !fi.Mode().IsRegular() || r.Linked || fi.Size() == 0 {
					t.Errorf("not a real file: %+v %v %v", r, fi, err)
				}
			}
			if placed != 2 {
				t.Fatalf("placed %d", placed)
			}
			if left, _ := filepath.Glob(filepath.Join(w.dl, unpackPrefix+"*")); len(left) != 0 {
				t.Errorf("unpack left: %v", left)
			}
		})
	}
}

// A finished unpack is used again only when this download made it, or nothing
// says who did.
func TestFinishedUnpackOfAnotherDownloadIsNotUsed(t *testing.T) {
	ctx := context.WithValue(context.Background(), unpackOwnerKey{}, "ours")
	for _, tc := range []struct {
		name, owner string
		done, want  bool
	}{{"ours", "ours", true, true}, {"no owner file", "", true, true}, {"another's", "theirs", true, false}, {"not finished", "ours", false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.done {
				write(t, filepath.Join(dir, unpackDone), 1)
			}
			if tc.owner != "" {
				if err := os.WriteFile(filepath.Join(dir, unpackOwner), []byte(tc.owner), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := reusableUnpack(ctx, dir); got != tc.want {
				t.Fatalf("got %v", got)
			}
		})
	}
}

// A removal cut off half way keeps the owner file, so it is finished later.
func TestRemoveUnpackKeepsTheOwnerUntilTheEnd(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root removes anything")
	}
	dir := filepath.Join(t.TempDir(), unpackName(1))
	write(t, filepath.Join(dir, "set0", "a.mkv"), 10)
	write(t, filepath.Join(dir, unpackDone), 1)
	write(t, filepath.Join(dir, unpackOwner), 4)
	stuck := filepath.Join(dir, "set0")
	if err := os.Chmod(stuck, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o700) })
	if removeUnpack(dir) == nil {
		t.Fatal("removed a folder it may not empty")
	}
	if _, err := os.Stat(filepath.Join(dir, unpackOwner)); err != nil {
		t.Fatalf("the owner file went first: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, unpackDone)); err == nil {
		t.Fatal("a half removed unpack still reads as finished")
	}
	if err := os.Chmod(stuck, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := removeUnpack(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("left: %v", err)
	}
}

// A link an older version left into its removed unpack does not keep the spot:
// once the file counts as missing, the next import puts the real one there,
// packed again or a plain download placed as a link.
func TestImportReplacesADeadLinkIntoAnUnpack(t *testing.T) {
	for _, plain := range []bool{false, true} {
		t.Run(fmt.Sprint("plain ", plain), func(t *testing.T) { replacesDeadLink(t, plain) })
	}
}

func replacesDeadLink(t *testing.T, plain bool) {
	w := showSetup(t, []int{1, 2})
	zipDownload(t, w.s, w.dl, w.dlID, ep(1), ep(2))
	im := &Importer{Store: w.s, SavePath: w.dl}
	imp, err := im.Import(context.Background(), w.dlID, false, domain.System)
	if err != nil {
		t.Fatal(err)
	}
	var targets []string
	for i, r := range imp.Result {
		if r.Outcome == "placed" {
			p := imp.Plan[i].TargetPath
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(w.dl, unpackName(w.dlID), "set0", filepath.Base(imp.Plan[i].SourceFile)), p); err != nil {
				t.Fatal(err)
			}
			targets = append(targets, p)
		}
	}
	if err := w.s.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE files SET state = 'missing'"); err != nil {
			return err
		}
		if plain {
			// The same episodes, not packed this time, through a link pair.
			if _, err := tx.Exec("UPDATE downloaders SET path_map = ?", linkPair(w.dl)); err != nil {
				return err
			}
			var d domain.Download
			if err := database.Get(context.Background(), tx, "downloads", w.dlID, &d); err != nil {
				return err
			}
			d.FilesSeen = nil
			for _, n := range []int{1, 2} {
				write(t, filepath.Join(w.dl, packName, ep(n)), 2048)
				d.FilesSeen = append(d.FilesSeen, domain.SeenFile{Name: packName + "/" + ep(n), Size: 2048})
			}
			if err := os.Remove(filepath.Join(w.dl, packName, "packed.zip")); err != nil {
				return err
			}
			if err := database.Update(tx, "downloads", &d, domain.System); err != nil {
				return err
			}
		}
		_, err := tx.Exec("UPDATE slots SET state = 'downloading', active_download_id = ? WHERE id IN (?, ?)", w.dlID, w.slots[1], w.slots[2])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if imp, err = im.Import(context.Background(), w.dlID, false, domain.System); err != nil || imp.State != "done" {
		t.Fatalf("%v %+v", err, imp)
	}
	for _, p := range targets {
		to, _ := os.Readlink(p)
		if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() || inUnpack(to) {
			t.Errorf("still does not play: %s -> %s %v", p, to, err)
		}
	}
	if len(targets) != 2 {
		t.Fatalf("targets %v", targets)
	}
}

func linkPair(dir string) string {
	return fmt.Sprintf(`[{"theirs":%q,"ours":%q,"link":true}]`, dir, dir)
}

// A link that still plays something else is never removed, also when the copy
// then fails; a dead one and one to the file being placed go.
func TestOnlyADeadOrOwnUnpackLinkIsRemoved(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, unpackName(2), "a.mkv")
	other := filepath.Join(root, unpackName(1), "b.mkv")
	write(t, src, 10)
	write(t, other, 10)
	for _, tc := range []struct {
		name, to string
		kept     bool
	}{{"plays another", other, true}, {"dead", filepath.Join(root, unpackName(1), "gone.mkv"), false}, {"the file itself", src, false},
		{"dead, not into an unpack", filepath.Join(root, "mount", "gone.mkv"), true}} {
		t.Run(tc.name, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "a.mkv")
			if err := os.Symlink(tc.to, target); err != nil {
				t.Fatal(err)
			}
			full := errors.New("disk full")
			place(mediafiles.PlanStep{SourceFile: src, TargetPath: target, Method: "hardlink"},
				Ops{Link: func(string, string) error { return full }, Copy: func(string, string) error { return full }}, time.Time{})
			if to, err := os.Readlink(target); (err == nil && to == tc.to) != tc.kept {
				t.Fatalf("link %q %v", to, err)
			}
		})
	}
}

// The old link stays when nothing can take its place: the download is away for
// now, or source and target are that same link by two paths.
func TestUnpackLinkStaysWithoutAnotherSource(t *testing.T) {
	old := linkPairsOn.Swap(true)
	t.Cleanup(func() { linkPairsOn.Store(old) })
	for _, symlink := range []bool{false, true} {
		for _, away := range []bool{true, false} {
			t.Run(fmt.Sprint("linked ", symlink, ", source away ", away), func(t *testing.T) {
				root := t.TempDir()
				video := filepath.Join(root, unpackName(1), "a.mkv")
				target := filepath.Join(root, "library", "a.mkv")
				src := filepath.Join(root, "downloads", "a.mkv")
				if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(video, target); err != nil {
					t.Fatal(err)
				}
				if !away {
					write(t, video, 10)
					if err := os.Symlink(filepath.Dir(target), filepath.Dir(src)); err != nil {
						t.Fatal(err)
					}
				}
				r := place(mediafiles.PlanStep{SourceFile: src, TargetPath: target, Method: "hardlink", Symlink: symlink},
					Ops{Link: os.Link, Copy: func(string, string) error { return errors.New("no copy") }}, time.Time{})
				if away && r.Outcome != "failed" {
					t.Errorf("outcome %+v", r)
				}
				if to, err := os.Readlink(target); err != nil || to != video {
					t.Fatalf("the link is gone: %q %v (%+v)", to, err, r)
				}
			})
		}
	}
}

// packed turns the download's files into one zip.
func packed(t *testing.T, s *database.Store, dl, folder string, id int64, names ...string) {
	t.Helper()
	fakeDisk(t, 10<<30)
	for _, n := range names {
		_ = os.Remove(filepath.Join(dl, folder, n))
	}
	b := zipOf(t, names...)
	write(t, filepath.Join(dl, folder, "packed.zip"), 1)
	if err := os.WriteFile(filepath.Join(dl, folder, "packed.zip"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(context.Background(), func(tx *sql.Tx) error {
		var d domain.Download
		if err := database.Get(context.Background(), tx, "downloads", id, &d); err != nil {
			return err
		}
		d.FilesSeen = []domain.SeenFile{{Name: filepath.ToSlash(filepath.Join(folder, "packed.zip")), Size: int64(len(b))}}
		if err := database.Update(tx, "downloads", &d, domain.System); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE downloaders SET path_map = ?", linkPair(dl))
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// A packed movie and a packed album through a link pair are real files too.
func TestPackedMovieAndAlbumAreNeverLinked(t *testing.T) {
	check := func(t *testing.T, s *database.Store, dlID int64, want int) {
		imp, err := (&Importer{Store: s}).Import(context.Background(), dlID, false, domain.System)
		if err != nil {
			t.Fatal(err)
		}
		real := 0
		for i, r := range imp.Result {
			if r.Outcome != "placed" {
				continue
			}
			if fi, err := os.Lstat(imp.Plan[i].TargetPath); err != nil || !fi.Mode().IsRegular() || r.Linked {
				t.Errorf("not a real file: %s %v", imp.Plan[i].TargetPath, err)
			}
			real++
		}
		if real != want {
			t.Fatalf("placed %d of %d: %+v", real, want, imp.Result)
		}
	}
	t.Run("movie", func(t *testing.T) {
		w := setup(t)
		packed(t, w.s, w.dl, "", w.dlID, relName+".mkv")
		check(t, w.s, w.dlID, 1)
	})
	t.Run("album", func(t *testing.T) {
		tracks := []string{"01 - Dawn.flac", "02 - Glass River.flac", "03 - Night Train.flac"}
		w := albumSetup(t, 1, tracks...)
		packed(t, w.s, w.dl, albumRel, w.dlID, tracks...)
		check(t, w.s, w.dlID, 3)
	})
}

package importer

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// sweepUnpacks removes the unpacks nothing needs any more (see unneededUnpacks),
// in a download's folder or one below it. A folder is looked through when a
// download with it is done with, and once after a start, so an unused app leaves
// the disk asleep.
func (im *Importer) sweepUnpacks(ctx context.Context) error {
	gone, err := unneededUnpacks(ctx, im.Store.Read(), im.unpackGone)
	if err != nil {
		return err
	}
	// The unpack names to look for, by the folder to look in.
	want := map[string]map[string]int64{}
	for id, u := range gone {
		if !im.unpackGone[id] {
			if want[u.root] == nil {
				want[u.root] = map[string]int64{}
			}
			want[u.root][unpackName(id)] = id
		}
	}
	found := map[string]int64{}
	later := map[int64]bool{} // not looked at or not removed: tried again
	for root, names := range want {
		ents, err := os.ReadDir(root)
		// A folder that is gone holds no unpack; one of a share that is away is
		// looked at again after the next start.
		failed := mayReadLater(err)
		for _, e := range ents {
			// A link is never a folder here, so nothing is reached through one.
			if !e.IsDir() {
				continue
			}
			p := filepath.Join(root, e.Name())
			if id, ok := names[e.Name()]; ok {
				found[p] = id
				continue
			}
			inside, err := os.ReadDir(p)
			failed = failed || mayReadLater(err)
			for _, in := range inside {
				if id, ok := names[in.Name()]; ok && in.IsDir() {
					found[filepath.Join(p, in.Name())] = id
				}
			}
		}
		if failed {
			for _, id := range names {
				later[id] = true
			}
		}
	}
	if len(found) > 0 {
		// Imports, by hand too, read an unpack under this lock. A long copy
		// holds it: the next call tries again.
		wait, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		unlock, err := im.Store.LockFilesCtx(wait)
		if errors.Is(err, context.DeadlineExceeded) {
			return nil
		} else if err != nil {
			return err
		}
		defer unlock()
		// A Slot may have taken a download up again meanwhile.
		still, err := unneededUnpacks(ctx, im.Store.Read(), nil)
		if err != nil {
			return err
		}
		for dir, id := range found {
			u, ok := still[id]
			if !ok {
				delete(gone, id)
				continue
			}
			if _, busy := unpacking.Load(id); busy {
				later[id] = true
				continue
			}
			ours, err := ourUnpack(ctx, im.Store.Read(), dir, id, u.mark)
			if err != nil {
				log.Printf("importer: reading whose unpack %s is: %v", dir, err)
			}
			// One that cannot be removed is tried again after the next start.
			if ours {
				if err := removeUnpack(dir); err != nil {
					log.Printf("importer: removing the unpack %s: %v", dir, err)
				}
			}
		}
	}
	im.unpackGone = map[int64]bool{}
	for id := range gone {
		if !later[id] {
			im.unpackGone[id] = true
		}
	}
	return nil
}

// unpackOwner is the file in an unpack that says which download made it: the
// download's time of creation. Two installs that share a download folder number
// their downloads alike, not their times.
const unpackOwner = ".holyarrs-owner"

type unpackOwnerKey struct{}

func withUnpackMark(ctx context.Context, d domain.Download) context.Context {
	return context.WithValue(ctx, unpackOwnerKey{}, database.FormatTime(d.CreatedAt))
}

// markUnpack writes the owner into a new unpack. A failure only means the
// sweep leaves the folder.
func markUnpack(ctx context.Context, dir string) {
	mark, _ := ctx.Value(unpackOwnerKey{}).(string)
	if mark == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o777); err == nil {
		_ = os.WriteFile(filepath.Join(dir, unpackOwner), []byte(mark), 0o666)
	}
}

// ourUnpack says whether this install made the unpack in dir. One without an
// owner file is from an older version: ours only if a file an import of the
// download wrote down is still in it. What nothing shows is left.
func ourUnpack(ctx context.Context, db *sql.DB, dir string, downloadID int64, mark string) (bool, error) {
	b, err := os.ReadFile(filepath.Join(dir, unpackOwner))
	if !errors.Is(err, fs.ErrNotExist) {
		return err == nil && string(b) == mark, err
	}
	imps, err := database.Select[mediafiles.Import](ctx, db, "imports", "download_id = ?", downloadID)
	if err != nil {
		return false, err
	}
	for _, imp := range imps {
		for _, st := range imp.Plan {
			if src := filepath.Clean(st.SourceFile); under(dir, src) {
				if _, err := os.Lstat(src); err == nil {
					return true, nil
				}
			}
		}
	}
	log.Printf("importer: leaving the unpack %s: nothing shows that this HolyArrs made it", dir)
	return false, nil
}

// mayReadLater says whether a folder could not be read but may be another time.
// One HolyArrs may never open (lost+found) is not that.
func mayReadLater(err error) bool {
	return err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrPermission) &&
		!errors.Is(err, syscall.ENOTDIR) // a save path that is the file itself
}

// endedDownload is what the sweep reads of a download.
type endedDownload struct {
	ID           int64     `db:"id"`
	CreatedAt    time.Time `db:"created_at"`
	DownloaderID int64     `db:"downloader_id"`
	SlotIDs      []int64   `db:"slot_ids,json"`
	State        string    `db:"state"`
	SavePath     string    `db:"save_path"`
}

type unneededUnpack struct{ root, mark string }

// unneededUnpacks lists the downloads whose unpack nothing needs: no Slot waits
// on it, and it has ended, or it is finished and no file of it is left for a
// person to place for a title still there. The files of one in done are not
// asked about again. A Downloader with a link pair is left out: its Library
// links may point into an unpack.
func unneededUnpacks(ctx context.Context, db *sql.DB, done map[int64]bool) (map[int64]unneededUnpack, error) {
	dls, err := database.Select[domain.Downloader](ctx, db, "downloaders", "1 = 1")
	if err != nil {
		return nil, err
	}
	maps := map[int64][]domain.PathMap{}
	for _, dr := range dls {
		if !domain.HasLinkPair(dr.PathMap) {
			maps[dr.ID] = dr.PathMap
		}
	}
	ended, err := database.Select[endedDownload](ctx, db, "downloads",
		"state IN ('finished', 'seeding', 'cleaned', 'vanished', 'failed') AND save_path != '' AND "+mediafiles.NoSlotHoldsSQL)
	if err != nil {
		return nil, err
	}
	gone := map[int64]unneededUnpack{}
	slots := map[int64][]int64{}
	var finished []int64
	for _, d := range ended {
		pm, ok := maps[d.DownloaderID]
		if !ok {
			continue
		}
		if root, ok := domain.MapPath(d.SavePath, pm); ok {
			gone[d.ID] = unneededUnpack{filepath.Clean(root), database.FormatTime(d.CreatedAt)}
			if (d.State == "finished" || d.State == "seeding") && !done[d.ID] {
				finished = append(finished, d.ID)
				slots[d.ID] = d.SlotIDs
			}
		}
	}
	left, err := mediafiles.UnmatchedWaiting(ctx, db, finished)
	if err != nil {
		return nil, err
	}
	for id := range left {
		// A deleted title has nothing left to place.
		if slices.ContainsFunc(slots[id], func(sid int64) bool {
			var sl mediafiles.Slot
			return mediafiles.LoadSlot(ctx, db, sid, &sl) != nil || sl.State != mediafiles.SlotRemoved
		}) {
			delete(gone, id)
		}
	}
	return gone, nil
}

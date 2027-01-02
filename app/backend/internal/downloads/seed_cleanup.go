package downloads

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/importer"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// Remove after seeding: a torrent HolyArrs grabbed and imported leaves its
// Downloader once seeding is done, when the Downloader is set to do that (off
// by default). Seeding is done when the client stopped the torrent itself, or
// when the Downloader's ratio or time goal is met (qBittorrent and rTorrent).
// An Indexer's goal is waited for on Transmission, Deluge and aria2 too.
// The download files go too only when asked and only when that is safe.

var (
	// ErrSeedTorrent means removing after seeding was asked of a Usenet Downloader.
	ErrSeedTorrent = errors.New("removing after seeding is for torrent Downloaders")
	// ErrSeedGoal means the seeding goal is out of range or the Downloader cannot report it.
	ErrSeedGoal = errors.New("a seeding goal works with qBittorrent and rTorrent: a ratio above 0 and up to 1000, or 1 minute to 1 year")
)

// SeedingChoice is what a Downloader does with a torrent once it is imported
// and seeding is done.
type SeedingChoice struct {
	Remove      bool     `json:"remove"`
	Ratio       *float64 `json:"ratio"`
	Minutes     *int     `json:"minutes"`
	DeleteFiles bool     `json:"delete_files"`
}

// seedGoalAdapters can report a torrent's ratio and seeding time reliably.
var seedGoalAdapters = map[string]bool{"qbittorrent": true, "rtorrent": true}

// indexerGoalAdapters report them too, but are only held to an Indexer's goal,
// which they also get when the torrent is sent. A Downloader's own goal is
// refused for them. aria2 reports a ratio but no seeding time.
var indexerGoalAdapters = map[string]bool{"transmission": true, "deluge": true, "aria2": true}

// applySeeding checks c and stores it on d.
func applySeeding(c SeedingChoice, d *domain.Downloader) error {
	if c.Ratio != nil && (*c.Ratio <= 0 || *c.Ratio > 1000) || c.Minutes != nil && (*c.Minutes < 1 || *c.Minutes > 525600) {
		return ErrSeedGoal
	}
	if (c.Ratio != nil || c.Minutes != nil) && !seedGoalAdapters[d.Adapter] {
		return ErrSeedGoal
	}
	if c.Remove && d.Protocol != "torrent" {
		return ErrSeedTorrent
	}
	d.AfterImport = "leave"
	if c.Remove {
		d.AfterImport = "remove"
	}
	d.SeedGoal = domain.SeedGoal{Ratio: c.Ratio, Minutes: c.Minutes, DeleteFiles: c.DeleteFiles}
	return nil
}

// seedingView is d's choice as the API shows it.
func seedingView(d domain.Downloader) SeedingChoice {
	return SeedingChoice{Remove: d.AfterImport == "remove", Ratio: d.SeedGoal.Ratio, Minutes: d.SeedGoal.Minutes, DeleteFiles: d.SeedGoal.DeleteFiles}
}

// tidy runs the slow checks beside the Downloader health check: remove after
// seeding, and the dead or crawling torrent rule.
func (m *Manager) tidy(ctx context.Context) {
	if m.Store == nil {
		return
	}
	m.cleanSeeded(ctx)
	m.deadRule(ctx)
}

// cleanSeeded removes every candidate whose seeding is done. Candidates are
// read from their Downloader by hash, never from a background list.
func (m *Manager) cleanSeeded(ctx context.Context) {
	found, refused, err := seedCandidates(ctx, m.Store.Read())
	if err != nil || len(found) == 0 {
		return
	}
	// Only after a done import, with nothing placing or waiting for a person.
	// A torrent Discard marked goes while its refusal is still the last word;
	// one imported by hand since goes as any imported torrent.
	var list []domain.Download
	ids := make([]int64, 0, len(found))
	for _, d := range found {
		ids = append(ids, d.ID)
	}
	// A video no episode fits keeps its torrent: it is the only copy (#2571).
	unmatched, uerr := mediafiles.UnmatchedWaiting(ctx, m.Store.Read(), ids)
	for _, d := range found {
		if uerr != nil || len(unmatched[d.ID]) > 0 {
			continue
		}
		ok, err := mediafiles.ImportSettled(ctx, m.Store.Read(), d.ID, d.SlotIDs)
		refused[d.ID] = err == nil && !ok && refused[d.ID]
		if refused[d.ID] {
			ok, err = mediafiles.ImportRefused(ctx, m.Store.Read(), d.ID, d.SlotIDs)
		} else if err == nil && ok {
			var owed bool
			owed, err = mediafiles.SlotsOwed(ctx, m.Store.Read(), d.ID, d.SlotIDs)
			ok = !owed
		}
		if err == nil && ok {
			list = append(list, d)
		}
	}
	for did, dls := range byDownloader(list) {
		if ctx.Err() != nil {
			return
		}
		var dr domain.Downloader
		if database.Get(ctx, m.Store.Read(), "downloaders", did, &dr) != nil || readOnlyFor(dr) {
			continue
		}
		e, err := m.engine(ctx, dr)
		if err != nil {
			continue
		}
		jobs, err := readByHash(ctx, e, dr, dls)
		if err != nil {
			continue
		}
		var global *qbitGlobalLimits
		globalRead := false
		for _, d := range dls {
			j, ok := jobs[strings.ToLower(d.ExternalID)]
			if !ok || packStillOpen(ctx, m.Store.Read(), d) {
				continue
			}
			g := dr.SeedGoal
			sg, err := sourceSeedGoal(ctx, m.Store.Read(), d)
			if err != nil {
				continue // a goal that cannot be read is not "no goal"
			}
			if sg != nil {
				g = *sg
			}
			// A plugin that reports neither number cannot be held to the goal, so
			// its stop decides. The built-in apps report 0 for nothing seeded yet.
			indexer := sg != nil && !(m.pluginServed(dr) && j.Ratio <= 0 && j.SeedingTime <= 0)
			// aria2 reports no seeding time, so its stop meets a time goal when its
			// own options held the torrent to it.
			if indexer && sg.Minutes != nil && dr.Adapter == "aria2" && clientStopped(dr.Adapter, j) {
				held, err := aria2Held(ctx, e, d.ExternalID, *sg, j.Ratio)
				if err != nil {
					continue
				}
				indexer = !held
			}
			// No goal anywhere: a paused qBittorrent torrent is done only
			// once it hit a share limit, so a pause by hand keeps it.
			if !hasSeedGoal(dr, g, indexer) && dr.Adapter == "qbittorrent" && clientStopped(dr.Adapter, j) {
				if !globalRead {
					globalRead = true
					global = m.globalLimitsOf(ctx, dr)
				}
				if met, known := qbitLimitMet(j, global, m.now()); known && !met {
					continue
				}
			}
			if why := seedingDoneGoal(dr, g, indexer, j); why != "" {
				m.removeSeeded(ctx, dr, e, d, j, why, refused[d.ID])
			} else if sg != nil && hasSeedGoal(dr, g, indexer) && clientStopped(dr.Adapter, j) {
				m.saySeedGoalWaits(ctx, dr, d)
			}
		}
	}
}

// saySeedGoalWaits says once in History why a stopped torrent is still there.
func (m *Manager) saySeedGoalWaits(ctx context.Context, dr domain.Downloader, d domain.Download) {
	next := "Resume it, or remove it by hand. If it won't resume, raise the torrent's own seeding limit there first"
	if dr.Adapter == "aria2" {
		next = "aria2 cannot resume it, so remove it by hand"
	}
	said := dr.Name + " stopped seeding it, but does not report the Indexer's seed goal as met, so it stays there. " + next
	last, err := m.Store.LastDownloadEvent(ctx, d.ID, "download_seed_goal")
	if err != nil || strings.Contains(last, `"seed_waits"`) {
		return
	}
	m.eventWith(ctx, &d, "download_seed_goal", said, map[string]any{"seed_waits": true})
}

func byDownloader(list []domain.Download) map[int64][]domain.Download {
	out := map[int64][]domain.Download{}
	for _, d := range list {
		out[d.DownloaderID] = append(out[d.DownloaderID], d)
	}
	return out
}

// readByHash reads the given downloads from their Downloader. rTorrent reads
// them by hash in one call; the others list HolyArrs's categories.
func readByHash(ctx context.Context, e Engine, dr domain.Downloader, dls []domain.Download) (map[string]Job, error) {
	ids := make([]string, 0, len(dls))
	want := map[string]bool{}
	for _, d := range dls {
		id := strings.ToLower(d.ExternalID)
		ids, want[id] = append(ids, id), true
	}
	var jobs []Job
	err := ErrNotSupported
	if al, ok := e.(ActiveLister); ok {
		jobs, err = al.ListActive(ctx, ids)
	}
	if errors.Is(err, ErrNotSupported) {
		jobs, err = listCategories(ctx, e, dr.Categories())
	}
	if err != nil {
		return nil, err
	}
	out := map[string]Job{}
	for _, j := range jobs {
		if id := strings.ToLower(j.ID); want[id] {
			out[id] = j
		}
	}
	return out, nil
}

// packStillOpen reports a season pack fetched a few episodes at a time that
// still has episodes after the cursor that Widen can switch on. Earlier
// skipped episodes, already-owned episodes, and non-episode files (samples,
// .nfo) never keep a pack open forever.
func packStillOpen(ctx context.Context, db *sql.DB, d domain.Download) bool {
	if d.PackFiles == nil {
		return false
	}
	if len(d.PackFiles) == 0 {
		return true
	}
	cursor := -1
	for i, f := range d.PackFiles {
		if f.On {
			cursor = i
		}
	}
	for i := cursor + 1; i < len(d.PackFiles); i++ {
		// One being searched right now, or to be tried again, is still to come.
		ok, err := packSlotsWanted(ctx, db, d.PackFiles[i].Slots, mediafiles.SlotSearching, mediafiles.SlotFailed)
		if err != nil || ok {
			return true
		}
	}
	return false
}

// seedingDone says why seeding of j is done, or "" while it is not. An errored
// torrent is never done.
func seedingDone(dr domain.Downloader, j Job) string {
	return seedingDoneGoal(dr, dr.SeedGoal, false, j)
}

// checksGoal says a goal can be checked on adapter; indexer says the goal is
// the Indexer's.
func checksGoal(adapter string, indexer bool) bool {
	return seedGoalAdapters[adapter] || indexer && indexerGoalAdapters[adapter]
}

// hasSeedGoal says g is a goal dr can check.
func hasSeedGoal(dr domain.Downloader, g domain.SeedGoal, indexer bool) bool {
	return checksGoal(dr.Adapter, indexer) && ((g.Ratio != nil && *g.Ratio > 0) || (g.Minutes != nil && *g.Minutes > 0))
}

// seedingDoneGoal is seedingDone with goal g: the Source's when it has one,
// else the Downloader's. indexer says which.
func seedingDoneGoal(dr domain.Downloader, g domain.SeedGoal, indexer bool, j Job) string {
	if j.State != StateFinished || j.Progress < 1 || clientError(j.Detail) {
		return ""
	}
	// With a goal set, a pause (by hand or by a lower client limit) is not
	// enough: the goal must be met too.
	if !hasSeedGoal(dr, g, indexer) && clientStopped(dr.Adapter, j) {
		return dr.Name + " stopped seeding it"
	}
	if !checksGoal(dr.Adapter, indexer) {
		return ""
	}
	// Transmission's idle limit (our time goal) counts from the last data
	// moved, just before seeding began, so it can stop a moment short.
	var timeShort int64
	if dr.Adapter == "transmission" && clientStopped(dr.Adapter, j) {
		timeShort = 5
	}
	// A ratio or time of 0 is unknown and never meets a goal.
	if g.Ratio != nil && *g.Ratio > 0 && j.Ratio > 0 && j.Ratio >= *g.Ratio {
		return fmt.Sprintf("it reached the ratio goal of %s", trimFloat(*g.Ratio))
	}
	if g.Minutes != nil && *g.Minutes > 0 && j.SeedingTime > 0 && j.SeedingTime >= int64(*g.Minutes)*60-timeShort {
		return fmt.Sprintf("it seeded for the %d minute goal", *g.Minutes)
	}
	return ""
}

func trimFloat(f float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", f), "0"), ".")
}

// clientStopped reports a finished torrent its client stopped or paused by
// itself, with no error.
func clientStopped(adapter string, j Job) bool {
	if j.State != StateFinished || j.Progress < 1 || clientError(j.Detail) {
		return false
	}
	switch adapter {
	case "qbittorrent":
		return j.Detail == "pausedUP" || j.Detail == "stoppedUP"
	case "transmission":
		return j.Detail == "0"
	case "deluge":
		return strings.EqualFold(j.Detail, "paused")
	case "rtorrent", "aria2":
		return j.Detail == "complete"
	}
	return false
}

func clientError(detail string) bool {
	return strings.Contains(strings.ToLower(detail), "error") || detail == "missingFiles" || detail == "unknown"
}

// removeSeeded ends d as cleaned and asks the Downloader to let go of it. A
// client that does not answer is asked again on a later sync. A refused
// download placed nothing in the Library, so its files go with it, as
// Remove failed downloads says, unless keepFilesWhy keeps them.
func (m *Manager) removeSeeded(ctx context.Context, dr domain.Downloader, e Engine, d domain.Download, j Job, why string, refused bool) {
	if m.leftThere(ctx, e, d) {
		return
	}
	if d.PackFiles != nil {
		// Widen may be switching on more of this pack: wait for it, then look again.
		m.packMu.Lock()
		defer m.packMu.Unlock()
		if database.Get(ctx, m.Store.Read(), "downloads", d.ID, &d) != nil || packStillOpen(ctx, m.Store.Read(), d) {
			return
		}
	}
	deleteFiles, kept := dr.SeedGoal.DeleteFiles || refused, ""
	if deleteFiles {
		if kept = m.keepFilesWhy(ctx, e, dr, j); kept != "" {
			deleteFiles = false
		}
	}
	if refused {
		why += "; its import was refused"
	}
	reason := "removed after seeding: " + why
	next := d
	next.State, next.StateReason, next.Speed, next.UpSpeed, next.Seeds, next.Peers, next.ETA = "cleaned", &reason, 0, 0, 0, 0, nil
	cleanNow := m.now()
	next.CleanedAt = &cleanNow
	var done bool
	if err := m.Store.Write(ctx, func(tx *sql.Tx) error {
		var err error
		done, err = markSeeded(tx, &next, deleteFiles)
		return err
	}); err != nil || !done {
		return
	}
	m.publish("download", next)
	if err := e.Remove(ctx, d.ExternalID, deleteFiles); err != nil && !errors.Is(err, ErrNotFound) {
		if why := refusal(err); why != "" {
			m.removalRefused(ctx, &next, dr, why, deleteFiles)
			return
		}
		m.removalLater(ctx, d.ID, "")
		m.event(ctx, &next, "download_not_removed", fmt.Sprintf("Could not remove the seeded download from %s: %v; HolyArrs tries again on the next sync", dr.Name, firstLine(err.Error())))
		return
	}
	m.removalDone(ctx, d.ID)
	said := "Removed from " + dr.Name + " after seeding (" + why + ")"
	switch {
	case deleteFiles:
		said = "Removed from " + dr.Name + " with its files after seeding (" + why + ")"
	case kept != "":
		said += "; its files were kept: " + kept
	}
	m.event(ctx, &next, "download_removed", said)
}

// keepFilesWhy says why a seeded torrent's files must stay, or "" when they
// may go: never when a Library folder is in or around them, when they are a
// whole save folder, when another torrent in the client uses them, when they
// are in or around HolyArrs's own data, or when a Library file is a link to them.
func (m *Manager) keepFilesWhy(ctx context.Context, e Engine, dr domain.Downloader, j Job) string {
	content := contentOf(j)
	if content == "" {
		return dr.Name + " did not say where they are"
	}
	local := filepath.Clean(mapLocal(content, dr.PathMap))
	keep, err := m.libraryFolders(ctx)
	if err != nil {
		return cantReadFolders
	}
	if inLibrary(local, keep) {
		return local + " is a Library folder or is in or around one"
	}
	roots := []string{m.SavePath}
	for _, pm := range dr.PathMap {
		roots = append(roots, pm.Ours)
	}
	for _, r := range roots {
		if r = strings.TrimSpace(r); r != "" && filepath.Clean(r) == local {
			return local + " is a whole save folder"
		}
	}
	// Usenet jobs never share their files with another job.
	if dr.Protocol != "usenet" {
		all, err := m.clientJobs(ctx, e, dr)
		if err != nil {
			return cantCheckShared
		}
		if why := sharedWhy(dr, all, j, func(Job) bool { return false }); why != "" {
			return why
		}
	}
	// Last, since these look at the disk.
	if importer.OwnData(local) {
		return local + nearOwnData
	}
	return m.linkedWhy(ctx, dr, j)
}

// contentOf is where a job's data is, as the client sees it.
func contentOf(j Job) string {
	if j.ContentPath != "" {
		return j.ContentPath
	}
	if j.SavePath != "" && j.Name != "" {
		if theirSep(j.SavePath) == `\` {
			return strings.TrimRight(j.SavePath, `\`) + `\` + j.Name
		}
		return path.Join(j.SavePath, j.Name)
	}
	return ""
}

// listEverything lists every torrent the client holds, as far as it can say,
// so a twin in another category is seen.
func listEverything(ctx context.Context, e Engine, dr domain.Downloader) ([]Job, error) {
	if al, ok := e.(AllLister); ok {
		jobs, err := al.ListAll(ctx)
		if !errors.Is(err, ErrNotSupported) {
			return jobs, err
		}
	}
	all, err := e.List(ctx, "")
	if err != nil {
		return nil, err
	}
	ours, err := listCategories(ctx, e, dr.Categories())
	if err != nil {
		return nil, err
	}
	return append(all, ours...), nil
}

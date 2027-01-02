package sources

import (
	"context"
	"database/sql"
	"log"
	"strings"

	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// refusedContent says a failed download was ended for what it held, or by a
// person, so its name stays refused on every protocol. SABnzbd translates its
// reasons: one not known here counts as a failed transfer, and the other
// download's files get the same fake and dangerous checks.
func refusedContent(why string) bool {
	for _, p := range []string{"fake files", "dangerous files", "marked failed", "the Downloader says Marked bad", "the Downloader says Deleted in NZBGet by hand"} {
		if strings.HasPrefix(why, p) {
			return true
		}
	}
	return strings.Contains(strings.ToLower(why), "unwanted ext")
}

// turnedDownNamesSQL reads the turned-down Releases of the given Slots in one
// scan of the releases_turned_down partial index, which only the exact index
// condition reaches. A list of Slots in the verdict narrows the Release to
// those. No DISTINCT: it makes SQLite leave the index.
const turnedDownNamesSQL = `SELECT j.value, r.id, r.name, COALESCE(r.info_hash, ''), r.protocol, COALESCE(json_extract(r.verdict, '$.turned_down_reason'), '')
	FROM releases r
	JOIN json_each(COALESCE(json_extract(r.verdict, '$.turned_down_slot_ids'), r.matched_slot_ids)) j
	WHERE (r.state = 'turned_down' OR json_extract(r.verdict, '$.turned_down_slot_ids') IS NOT NULL)
	AND j.value IN (SELECT value FROM json_each(?))`

// turnedDownNames lists, for each Slot, the names and info hashes of Releases
// turned down for it, whole or for it alone. One whose download failed counts
// for its own protocol only, unless what it held was refused (refusedContent).
func turnedDownNames(ctx context.Context, db *sql.DB, slotIDs []int64) (map[int64][]string, error) {
	out, err := readTurnedDownNames(ctx, db, slotIDs)
	if at, ok := atStart(ctx, "turned-down Releases", err); ok {
		return at.turned, nil
	}
	return out, err
}

// startLists are both lists as a feed check read them before it stored anything.
// One that stopped halfway would leave a title's other copies without a Release
// it now counts as seen, so a later failed read uses these instead.
type startLists struct {
	dangerous dangerousRels
	turned    map[int64][]string
}

type startListsKey struct{}

// atStart gives a feed check the lists it started with when a later read fails.
func atStart(ctx context.Context, what string, err error) (startLists, bool) {
	at, ok := ctx.Value(startListsKey{}).(startLists)
	if err == nil || !ok || ctx.Err() != nil {
		return at, false
	}
	log.Printf("sources: %s unread, using the list read when this feed check started: %v", what, err)
	return at, true
}

// withStartLists reads the lists for every Slot of the titles and keeps them on ctx.
func (s *Searcher) withStartLists(ctx context.Context, titles map[int64][]slotCtx) (context.Context, error) {
	var ids []int64
	for title := range titles {
		slots, err := filteredSlots(ctx, s.Store.Read(), title, nil)
		if err != nil {
			return ctx, err
		}
		ids = append(ids, slots...)
	}
	dangerous, err := s.dangerousSeen(ctx)
	if err != nil {
		return ctx, err
	}
	turned, err := turnedDownNames(ctx, s.Store.Read(), ids)
	return context.WithValue(ctx, startListsKey{}, startLists{dangerous, turned}), err
}

func readTurnedDownNames(ctx context.Context, db *sql.DB, slotIDs []int64) (map[int64][]string, error) {
	rows, err := db.QueryContext(ctx, turnedDownNamesSQL, jsonText(slotIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64][]string, len(slotIDs))
	seen := map[[2]int64]bool{}
	for rows.Next() {
		var slotID, releaseID int64
		var n, h, protocol, why string
		if err := rows.Scan(&slotID, &releaseID, &n, &h, &protocol, &why); err != nil {
			return nil, err
		}
		k := [2]int64{slotID, releaseID}
		if seen[k] {
			continue // the Release lists the Slot twice
		}
		seen[k] = true
		if why, failed := strings.CutPrefix(why, "the download failed: "); failed && !refusedContent(why) {
			n = mediafiles.FailedOn(protocol, n)
		}
		out[slotID] = append(out[slotID], n)
		if h != "" {
			out[slotID] = append(out[slotID], h)
		}
	}
	return out, rows.Err()
}

// turnedDown lists names and info hashes turned down for the Slot.
func (s *Searcher) turnedDown(ctx context.Context, slotID int64) ([]string, error) {
	names, err := turnedDownNames(ctx, s.Store.Read(), []int64{slotID})
	return mediafiles.TurnedDownKeys(names[slotID]), err
}

// turnedDownLists answers turnedDown for the Slots of one search. All of them
// are read together the first time one is asked for, so a search that matches
// nothing reads nothing. A Slot not named, or a failed read, is asked alone.
// When that fails too, err says so and the search must pick nothing.
type turnedDownLists struct {
	read    func(slotIDs []int64) (map[int64][]string, error)
	slotIDs []int64
	bySlot  map[int64][]string
	err     error
}

func (s *Searcher) turnedDownFor(ctx context.Context, slotIDs []int64) *turnedDownLists {
	return &turnedDownLists{slotIDs: slotIDs, read: func(ids []int64) (map[int64][]string, error) {
		return turnedDownNames(ctx, s.Store.Read(), ids)
	}}
}

// of lists the names and info hashes turned down for the Slot.
func (l *turnedDownLists) of(slotID int64) []string {
	if l.bySlot == nil {
		l.bySlot = make(map[int64][]string, len(l.slotIDs))
		if names, err := l.read(l.slotIDs); err == nil {
			for _, id := range l.slotIDs {
				l.bySlot[id] = mediafiles.TurnedDownKeys(names[id])
			}
		}
	}
	keys, ok := l.bySlot[slotID]
	if !ok && l.err == nil {
		names, err := l.read([]int64{slotID})
		if err != nil {
			l.err = err
			return nil
		}
		keys = mediafiles.TurnedDownKeys(names[slotID])
		l.bySlot[slotID] = keys
	}
	return keys
}

// slotIDs lists the Slots of the album's tracks.
func (set albumSet) slotIDs() []int64 {
	ids := make([]int64, 0, len(set.tracks))
	for i := range set.tracks {
		if set.tracks[i].sl != nil {
			ids = append(ids, set.tracks[i].sl.ID)
		}
	}
	return ids
}

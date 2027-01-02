package shows

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"
	"github.com/HolyArrs/holyarrs/app/backend/internal/sources"
)

// Show search (stage 3.2): an episode, a season or the whole show, by hand.

// SearchHandlers takes a show's part of POST /titles/{id}/search (served by
// sources, which hands show Titles to Search).
type SearchHandlers struct {
	Store *database.Store
	Queue *jobs.Queue
	// RetryImport, when set, goes first: an episode whose download (a season
	// pack, say) is on disk but failed to import is imported again, and its
	// season is not searched episode by episode.
	RetryImport sources.RetryImport
}

// Search queues the searches a person asked for on a show page: one
// episode Slot (slot_id), an episode's Slots (item_id), a season
// (season) or, with none of them, every season that has an episode
// kept up to date and looking. version_id narrows to one Version.
// choose false only lists the Releases, and needs an episode or a season.
func (h *SearchHandlers) Search(w http.ResponseWriter, r *http.Request, t mediafiles.Title, in sources.TitleSearchIn) {
	ctx := r.Context()
	db := h.Store.Read()
	listOnly := in.Choose != nil && !*in.Choose
	if listOnly && in.SlotID == nil && in.ItemID == nil && in.Season == nil {
		webserver.Fail(w, http.StatusBadRequest, "say which episode (slot_id or item_id) or season to list Releases for")
		return
	}
	vs, err := mediafiles.VersionsOfTitle(ctx, db, t.ID)
	if err != nil {
		webserver.Internal(w, "shows", err)
		return
	}
	if in.VersionID != nil {
		vs = slices.DeleteFunc(vs, func(v mediafiles.Version) bool { return v.ID != *in.VersionID })
		if len(vs) == 0 {
			webserver.Fail(w, http.StatusNotFound, "no such Version on this show")
			return
		}
	}
	by := actor(r)
	words := map[string]any{}
	wordsKey, msg := in.AddWords(words)
	if msg != "" {
		webserver.Fail(w, http.StatusBadRequest, msg)
		return
	}
	ids := []int64{}
	episode := func(slotID int64) error {
		params := map[string]any{"by_hand": true}
		key := "hand_search_slot:" + strconv.FormatInt(slotID, 10)
		if listOnly {
			params["choose"] = false
			key = "show_slot:" + strconv.FormatInt(slotID, 10)
		}
		maps.Copy(params, words)
		key += wordsKey
		id, _, err := h.Queue.Enqueue(ctx, jobs.KindSearchSlot, &domain.Subject{Type: "slot", ID: slotID}, params, key, by)
		if err == nil {
			ids = append(ids, id)
		}
		return err
	}
	season := func(partID, versionID int64, keptOnly bool, only []int64) error {
		params := map[string]any{"by_hand": true, "version_id": versionID}
		key := fmt.Sprintf("hand_search_season:%d:%d", partID, versionID)
		if keptOnly {
			params["kept_only"] = true
		}
		if listOnly {
			params["choose"] = false
			key = fmt.Sprintf("show_season:%d:%d", partID, versionID)
		}
		if only != nil {
			params["slot_ids"] = only
			key += fmt.Sprintf(":order:%d", *in.Season)
		}
		maps.Copy(params, words)
		key += wordsKey
		id, _, err := h.Queue.Enqueue(ctx, jobs.KindSearchSeason, &domain.Subject{Type: "part", ID: partID}, params, key, by)
		if err == nil {
			ids = append(ids, id)
		}
		return err
	}
	verOK := func(id int64) bool {
		return slices.ContainsFunc(vs, func(v mediafiles.Version) bool { return v.ID == id })
	}
	// The page's season is the chosen order's, which may be only some of a
	// stored TMDB season or parts of several.
	var inOrder []mediafiles.Item
	if in.Season != nil && t.FollowsOrder() {
		if inOrder, err = mediafiles.OrderSeasonItems(ctx, db, t.ID, *in.Season, true); err != nil {
			webserver.Internal(w, "shows", err)
			return
		}
		if len(inOrder) == 0 {
			webserver.Fail(w, http.StatusNotFound, "no such season")
			return
		}
	}
	retried, retriedParts, err := h.importFirst(r, t, listOnly, in, inOrder, verOK)
	if err != nil {
		webserver.Internal(w, "shows", err)
		return
	}
	switch {
	case in.SlotID != nil:
		var sl mediafiles.Slot
		if err := mediafiles.LoadSlot(ctx, db, *in.SlotID, &sl); err != nil || !mediafiles.ItemOfTitle(ctx, db, sl.ItemID, t.ID) || !verOK(sl.VersionID) {
			webserver.Fail(w, http.StatusNotFound, "no such Slot on this show")
			return
		}
		if retried[sl.ID] {
			break
		}
		if err := episode(sl.ID); err != nil {
			webserver.Internal(w, "shows", err)
			return
		}
	case in.ItemID != nil:
		if !mediafiles.ItemOfTitle(ctx, db, *in.ItemID, t.ID) {
			webserver.Fail(w, http.StatusNotFound, "no such episode on this show")
			return
		}
		slots, err := mediafiles.SlotsOfItem(ctx, db, *in.ItemID)
		if err != nil {
			webserver.Internal(w, "shows", err)
			return
		}
		for _, sl := range slots {
			if !verOK(sl.VersionID) || retried[sl.ID] {
				continue
			}
			if err := episode(sl.ID); err != nil {
				webserver.Internal(w, "shows", err)
				return
			}
		}
	case in.Season != nil:
		if t.FollowsOrder() {
			if err := h.searchOrderSeason(ctx, t.ID, inOrder, vs, retriedParts, season); err != nil {
				webserver.Internal(w, "shows", err)
				return
			}
			break
		}
		partID, err := mediafiles.SeasonPartID(ctx, db, t.ID, *in.Season)
		if err != nil {
			webserver.Fail(w, http.StatusNotFound, "no such season")
			return
		}
		for _, v := range vs {
			if retriedParts[partID] {
				break
			}
			if err := season(partID, v.ID, false, nil); err != nil {
				webserver.Internal(w, "shows", err)
				return
			}
		}
	default:
		// The whole show: every season with an episode kept up to date
		// that is looking for a copy, in a show and Version kept up to date.
		list, err := ShowSeasonsByHand(ctx, db, t.ID)
		if err != nil {
			webserver.Internal(w, "shows", err)
			return
		}
		for _, x := range list {
			if !verOK(x.VersionID) || retriedParts[x.PartID] {
				continue
			}
			if err := season(x.PartID, x.VersionID, true, nil); err != nil {
				webserver.Internal(w, "shows", err)
				return
			}
		}
	}
	webserver.WriteJSON(w, http.StatusAccepted, map[string]any{"job_ids": ids, "imports_again": len(retried)})
}

// searchOrderSeason queues the search of one season of the chosen episode
// order: a season search of each stored season it lies in, kept to its Slots.
func (h *SearchHandlers) searchOrderSeason(ctx context.Context, titleID int64, its []mediafiles.Item, vs []mediafiles.Version, retriedParts map[int64]bool,
	season func(partID, versionID int64, keptOnly bool, only []int64) error) error {
	slots, err := mediafiles.SlotsOfTitle(ctx, h.Store.Read(), titleID)
	if err != nil {
		return err
	}
	partOf := map[int64]int64{}
	var parts []int64
	for _, it := range its {
		if it.PartID == nil || retriedParts[*it.PartID] {
			continue
		}
		partOf[it.ID] = *it.PartID
		if !slices.Contains(parts, *it.PartID) {
			parts = append(parts, *it.PartID)
		}
	}
	for _, partID := range parts {
		for _, v := range vs {
			var only []int64
			for _, sl := range slots {
				if sl.VersionID == v.ID && partOf[sl.ItemID] == partID {
					only = append(only, sl.ID)
				}
			}
			if len(only) == 0 {
				continue
			}
			if err := season(partID, v.ID, false, only); err != nil {
				return err
			}
		}
	}
	return nil
}

// importFirst asks again for the import of the downloads the asked
// episodes wait on (see RetryImport) and returns those episodes' Slots and
// seasons. A list-only search changes nothing. inOrder holds the episodes of
// the season asked for when the show follows a chosen episode order.
func (h *SearchHandlers) importFirst(r *http.Request, t mediafiles.Title, listOnly bool, in sources.TitleSearchIn, inOrder []mediafiles.Item, verOK func(int64) bool) (map[int64]bool, map[int64]bool, error) {
	if h.RetryImport == nil || listOnly {
		return nil, nil, nil
	}
	ctx, db := r.Context(), h.Store.Read()
	slots, err := mediafiles.SlotsOfTitle(ctx, db, t.ID)
	if err != nil {
		return nil, nil, err
	}
	inSeason := func(mediafiles.Item) bool { return true }
	switch {
	case in.Season != nil && t.FollowsOrder():
		inSeason = func(it mediafiles.Item) bool {
			return slices.ContainsFunc(inOrder, func(o mediafiles.Item) bool { return o.ID == it.ID })
		}
	case in.Season != nil:
		season, err := mediafiles.SeasonPartID(ctx, db, t.ID, *in.Season)
		if err != nil {
			return nil, nil, nil
		}
		inSeason = func(it mediafiles.Item) bool { return *it.PartID == season }
	}
	partOf := map[int64]int64{}
	asked := []int64{}
	for _, sl := range slots {
		if sl.State != mediafiles.SlotNeedsADecision || sl.ActiveDownloadID == nil || !verOK(sl.VersionID) ||
			in.SlotID != nil && sl.ID != *in.SlotID || in.ItemID != nil && sl.ItemID != *in.ItemID {
			continue
		}
		var it mediafiles.Item
		if err := mediafiles.LoadItem(ctx, db, sl.ItemID, &it); err != nil || it.PartID == nil || !inSeason(it) {
			continue
		}
		partOf[sl.ID] = *it.PartID
		asked = append(asked, sl.ID)
	}
	if len(asked) == 0 {
		return nil, nil, nil
	}
	retried := h.RetryImport(ctx, asked, actor(r))
	parts := map[int64]bool{}
	for sid := range retried {
		parts[partOf[sid]] = true
	}
	return retried, parts, nil
}

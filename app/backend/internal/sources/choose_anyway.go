package sources

import (
	"fmt"
	"slices"
	"strings"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

const (
	replacesRule  = "replaces_too"
	protectedRule = "protected_copies"
)

// offer puts the episodes whose copy a listed season pack would not improve
// under that pack, and names every copy that choosing it anyway replaces.
// Protected copies are named and left out. With packAny a pack that passes
// keeps to the episodes it improves.
func offer(ss *mediafiles.SlotSet, covered, short, guarded []*epSlot, packAny bool) {
	warn := func(rule, detail string, ids []int64) {
		ss.MatchReasons = append(ss.MatchReasons, mediafiles.Reason{Step: "match", Rule: rule, Effect: "warn", Detail: detail, SlotIDs: ids})
	}
	if len(short) > 0 && (!packAny || len(ss.SlotIDs) == 0) {
		var ids, named []int64 // in the pack's order, which the row reads out
		var replaced []*epSlot
		for _, e := range covered {
			if e.sl == nil || !slices.Contains(short, e) && !slices.Contains(ss.SlotIDs, e.sl.ID) {
				continue
			}
			ids = append(ids, e.sl.ID)
			if e.hasFile {
				named, replaced = append(named, e.sl.ID), append(replaced, e)
			}
		}
		ss.SlotIDs = ids
		warn(replacesRule, "choosing it replaces "+spans(refsOf(replaced))+", also better copies", named)
	}
	if n := len(guarded); n > 0 {
		warn(protectedRule, spans(refsOf(guarded))+map[bool]string{true: " has a protected copy and stays", false: " have a protected copy and stay"}[n == 1], nil)
	}
}

func refsOf(eps []*epSlot) []mediafiles.EpisodeRef {
	out := make([]mediafiles.EpisodeRef, len(eps))
	for i, e := range eps {
		out[i] = e.ref
	}
	return out
}

// matchLine is the line a stored Release's verdict has under a match rule, or nil.
func matchLine(rel domain.Release, rule string) map[string]any {
	reasons, _ := rel.Verdict["reasons"].([]any)
	for _, x := range reasons {
		if m, _ := x.(map[string]any); m["step"] == "match" && m["rule"] == rule {
			return m
		}
	}
	return nil
}

// toldReplaced lists the Slots whose copy a person was told a confirmed pick of
// this Release replaces. Every other Slot follows the normal rules.
func toldReplaced(rel domain.Release, confirmed bool) (out []int64) {
	ids, _ := matchLine(rel, replacesRule)["slot_ids"].([]any)
	for _, id := range ids {
		if n, ok := id.(float64); ok && confirmed {
			out = append(out, int64(n))
		}
	}
	return out
}

// forOneEpisode fits a row to the list of one episode, where choosing takes
// that episode only: it drops what a season's pick would replace.
func forOneEpisode(v ReleaseView, slots []int64) ReleaseView {
	n := len(v.Reasons)
	v.Reasons = slices.DeleteFunc(v.Reasons, func(r Reason) bool { return r.Code == "match."+replacesRule || r.Code == "match."+protectedRule })
	if i := slices.IndexFunc(v.SlotIDs, func(id int64) bool { return slices.Contains(slots, id) }); i >= 0 && len(v.Reasons) < n {
		v.SlotID, v.SlotIDs = &v.SlotIDs[i], nil
	}
	return v
}

// epWhy is an episode a Release would not gain on, and why.
type epWhy struct {
	ref mediafiles.EpisodeRef
	why string
}

// whyText names the episodes with a better copy, or one as good, together, and
// every other reason by its episode.
func whyText(noGain []epWhy) string {
	var out []string
	seen := map[string]bool{}
	for _, x := range noGain {
		has, ok := strings.CutPrefix(x.why, "already has ")
		if !ok {
			out = append(out, x.ref.Label()+" "+x.why)
			continue
		}
		if seen[x.why] {
			continue
		}
		seen[x.why] = true
		var eps []mediafiles.EpisodeRef
		for _, y := range noGain {
			if y.why == x.why {
				eps = append(eps, y.ref)
			}
		}
		out = append(out, spans(eps)+" already "+hasOrHave(len(eps))+" "+has)
	}
	return strings.Join(out, "; ")
}

// spans names episodes in few words: three or more in a row as S01E01-E12.
func spans(eps []mediafiles.EpisodeRef) string {
	var out []string
	for i := 0; i < len(eps); {
		j := i
		for j+1 < len(eps) && eps[j+1].Season == eps[i].Season && eps[j+1].Episode == eps[j].Episode+1 {
			j++
		}
		if j-i < 2 {
			j = i
			out = append(out, eps[i].Label())
		} else {
			out = append(out, fmt.Sprintf("%s-E%02d", eps[i].Label(), eps[j].Episode))
		}
		i = j + 1
	}
	return strings.Join(out, ", ")
}

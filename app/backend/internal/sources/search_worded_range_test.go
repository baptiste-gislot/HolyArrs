package sources

import (
	"net/url"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

// A search reads a name against its own show; another title that the words
// before the run may belong to keeps it from being picked.
func TestSearchTakesAWordedRangeOnlyWhenNoOtherTitleCanBeMeant(t *testing.T) {
	for _, c := range []struct {
		name, other string // other is a change to the fixture's movie
		taken       bool
	}{
		{"Copper Valley Dual Audio 01-12 [1080p]", "", true},
		{"Copper Valley Uncut 01-12 1080p WEB-DL", "UPDATE titles SET kind = 'show', name = 'Copper Valley Uncut', state = 'active' WHERE kind = 'movie'", false},
		{"Copper Valley English 01-12 1080p WEB-DL", "UPDATE titles SET kind = 'show', name = 'Copper Valley English', state = 'active' WHERE kind = 'movie'", false},
		{"Copper Valley DUB 01-12 1080p WEB-DL", "UPDATE titles SET name = 'Copper Valley', year = 1987, state = 'active' WHERE kind = 'movie'", false},
		// Two shows of one name: the year says which.
		{"Copper Valley (2015) DUB 01-12 1080p WEB-DL", "UPDATE titles SET kind = 'show', name = 'Copper Valley', year = 1999, state = 'active' WHERE kind = 'movie'", true},
		{"Copper Valley DUB 01-12 1080p WEB-DL", "UPDATE titles SET kind = 'show', name = 'Copper Valley', year = 1999, state = 'active' WHERE kind = 'movie'", false},
	} {
		ts := &tvServer{answer: func(url.Values) []string { return []string{c.name + "|15000"} }}
		f := seedShow(t, ts.start(t), nil)
		for i := 4; i <= 12; i++ {
			exec(t, f.fixture, `INSERT INTO items (title_id, part_id, kind, numbers, name, air_date, air_day, runtime, keep_up_to_date, source_ids, created_at, created_by, updated_at, updated_by)
				SELECT title_id, part_id, kind, json_set(numbers, '$.episode', ?), name, air_date, air_day, runtime, keep_up_to_date, source_ids, created_at, created_by, updated_at, updated_by FROM items WHERE id = ?`, i, f.items["S01E01"])
			exec(t, f.fixture, `INSERT INTO slots (item_id, version_id, state, created_at, created_by, updated_at, updated_by)
				SELECT (SELECT max(id) FROM items), version_id, 'wanted', created_at, created_by, updated_at, updated_by FROM slots WHERE id = ?`, f.slots["S01E01"])
		}
		exec(t, f.fixture, "UPDATE items SET numbers = json_set(numbers, '$.absolute', json_extract(numbers, '$.episode')) WHERE json_extract(numbers, '$.season') = 1")
		if c.other != "" {
			exec(t, f.fixture, c.other)
		}
		runKind(t, f.fixture, &Searcher{Store: f.s}, jobs.KindSearchSeason, &domain.Subject{Type: "part", ID: f.parts[1]}, map[string]any{"version_id": f.verID})
		rel := relByName(t, f.fixture, c.name)
		if taken := rel.State == "chosen"; taken != c.taken || !c.taken && !hasCode(rel, "match.namesake") {
			t.Errorf("%s: %s %v", c.name, rel.State, reasonCodes(rel))
		}
	}
}

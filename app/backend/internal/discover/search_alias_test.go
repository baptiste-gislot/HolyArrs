package discover

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/metadata"
)

func aliasRow(id, name, lang string, votes int, original string) metadata.Movie {
	return metadata.Movie{Name: name, OriginalLanguage: lang, Votes: votes, IDs: map[string]string{"tmdb": id}, OtherNames: []string{original}}
}

// The rows as the metadata server answered "Ringu" on 31 December 2026, cut down.
func ringuRows() []metadata.Movie {
	return []metadata.Movie{
		aliasRow("1", "Ringu Doorbell", "en", 1, "Ringu Doorbell"),
		aliasRow("2", "Herbert v ringu", "cs", 0, "Herbert v ringu"),
		aliasRow("565", "The Ring", "en", 7073, "The Ring"),
		aliasRow("2671", "Ring", "ja", 1833, "リング"),
		aliasRow("921", "Cinderella Man", "en", 2579, "Cinderella Man"),
		aliasRow("9674", "Ring 0", "ja", 313, "リング０"),
		aliasRow("9669", "Ring 2", "ja", 496, "リング 2"),
	}
}

// aliasSource answers detail reads from a list of other names and keeps
// which ids were read.
type aliasSource struct {
	mu    sync.Mutex
	read  []string
	other map[string][]string
}

func (s *aliasSource) movie(_ context.Context, id string) (metadata.Movie, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.read = append(s.read, id)
	return metadata.Movie{Name: "x", OtherNames: s.other[id]}, nil
}

func (s *aliasSource) taken() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.read
	s.read = nil
	slices.Sort(out)
	return out
}

func aliasIDs(ms []metadata.Movie) (out []string) {
	for _, m := range ms {
		out = append(out, m.IDs["tmdb"])
	}
	return out
}

func TestSearchAliasComesFirst(t *testing.T) {
	ctx := context.Background()
	s := &aliasSource{other: map[string][]string{"tmdb:2671": {"リング", "Ringu"}}}
	got, n := WithAliasFirst(ctx, s.movie, " RINGU ", ringuRows())
	if !slices.Equal(aliasIDs(got), []string{"2671", "1", "2", "565", "921", "9674", "9669"}) || n != 1 {
		t.Fatalf("order %v, %d lifted", aliasIDs(got), n)
	}
	// The first four in the search's order whose names do not hold the words,
	// whatever their language.
	if read := s.taken(); !slices.Equal(read, []string{"tmdb:2671", "tmdb:565", "tmdb:921", "tmdb:9674"}) {
		t.Errorf("read %v", read)
	}

	// Several films share the other name: the most voted first.
	s.other["tmdb:9674"] = []string{"Ringu"}
	got, _ = WithAliasFirst(ctx, s.movie, "Ringu", []metadata.Movie{ringuRows()[5], ringuRows()[3]})
	if !slices.Equal(aliasIDs(got), []string{"2671", "9674"}) {
		t.Errorf("two with the name: %v", aliasIDs(got))
	}
	s.taken()

	// An empty entry named as typed does not stop the reads, and goes behind.
	got, _ = WithAliasFirst(ctx, s.movie, "Ringu", append([]metadata.Movie{aliasRow("7", "Ringu", "ja", 0, "")}, ringuRows()...))
	if !slices.Equal(aliasIDs(got)[:3], []string{"2671", "9674", "7"}) || got[2].Name != "Ringu" {
		t.Errorf("empty entry: %v", aliasIDs(got))
	}
	s.taken()

	// A well known film with the words as its original title needs no read.
	got, _ = WithAliasFirst(ctx, s.movie, "Cidade de Deus", []metadata.Movie{
		aliasRow("3", "City of Men", "pt", 200, "Cidade dos Homens"),
		aliasRow("598", "City of God", "pt", 7000, "Cidade de Deus"),
	})
	if read := s.taken(); len(read) != 0 || aliasIDs(got)[0] != "598" {
		t.Errorf("original title: read %v, order %v", read, aliasIDs(got))
	}

	// Results titled as typed keep the search's order, and a less known film
	// with the words as another name does not pass them.
	rows := []metadata.Movie{
		aliasRow("604", "The Matrix Reloaded", "en", 9000, "The Matrix Reloaded"),
		aliasRow("603", "The Matrix", "en", 20000, "The Matrix"),
		aliasRow("8", "The Matrix", "en", 0, "The Matrix"),
		aliasRow("9", "Matrica", "sr", 5, "The Matrix"),
	}
	got, _ = WithAliasFirst(ctx, s.movie, "The Matrix", rows)
	if read := s.taken(); len(read) != 0 || !slices.Equal(aliasIDs(got), aliasIDs(rows)) {
		t.Errorf("titled: read %v, order %v", read, aliasIDs(got))
	}

	// The words count, not a colon or full stop someone leaves out.
	rows = []metadata.Movie{aliasRow("10", "Other", "en", 1, ""), aliasRow("120", "The Fellowship of the Ring", "en", 29000, "Der Herr der Ringe: Die Gefährten")}
	if got, _ = WithAliasFirst(ctx, s.movie, "der herr der ringe die gefahrten", rows); aliasIDs(got)[0] != "120" {
		t.Errorf("punctuation: %v", aliasIDs(got))
	}
	s.taken()

	// A short name the results already carry still counts: many Japanese,
	// Korean and Chinese titles are that short.
	rows = []metadata.Movie{aliasRow("9674", "Ring 0", "ja", 313, "リング０"), aliasRow("2671", "Ring", "ja", 1833, "リング")}
	if got, n = WithAliasFirst(ctx, s.movie, "リング", rows); len(s.taken()) != 0 || n != 1 || aliasIDs(got)[0] != "2671" {
		t.Errorf("short original title: %v", aliasIDs(got))
	}

	// Nothing is read for short words, a year, or a name every result holds.
	for _, term := range []string{"rin", "Ringu 1998", "", "Ring"} {
		rows := ringuRows()[3:4]
		if got, _ := WithAliasFirst(ctx, s.movie, term, rows); len(s.taken()) != 0 || !slices.Equal(aliasIDs(got), aliasIDs(rows)) {
			t.Errorf("%q read or reordered", term)
		}
	}

	// A failed read, no match, and no answer in time leave the order.
	ctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	for _, bad := range []func(context.Context, string) (metadata.Movie, error){
		func(context.Context, string) (metadata.Movie, error) {
			return metadata.Movie{OtherNames: []string{"Ringu"}}, errors.New("down")
		},
		func(context.Context, string) (metadata.Movie, error) { return metadata.Movie{}, nil },
		func(ctx context.Context, _ string) (metadata.Movie, error) {
			<-ctx.Done()
			return metadata.Movie{}, ctx.Err()
		},
	} {
		got, _ := WithAliasFirst(ctx, bad, "Ringu", ringuRows())
		if !slices.Equal(aliasIDs(got), aliasIDs(ringuRows())) {
			t.Errorf("order %v", aliasIDs(got))
		}
	}
}

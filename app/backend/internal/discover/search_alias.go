package discover

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
	"github.com/HolyArrs/holyarrs/app/backend/internal/metadata"
)

// A foreign film is often listed under its English title while people know it
// by another one ("Ring", typed as "Ringu"). The source finds it by that
// name, but its search rows carry no alternative titles and sit in order of
// popularity, so it lands below looser matches.

// aliasReads is how many results one search reads the other names of, and
// aliasWait how long the search waits for them. A result already named
// as typed stops the reads only with aliasKnown votes: an empty entry under
// that name must not hide the film people mean.
const (
	aliasReads = 4
	aliasWait  = 3 * time.Second
	aliasKnown = 10
)

// WithAliasFirst puts first the movies that have exactly the typed words as a
// name other than their title, and have more votes than any result titled so;
// the most voted leads. It says how many those are. Unless a well known
// result is already named as typed, it reads the other names of the first
// results whose names do not hold the words, for 4 letters or more. A read
// that fails or is too slow finds nothing.
func WithAliasFirst(ctx context.Context, read func(context.Context, string) (metadata.Movie, error), term string, ms []metadata.Movie) ([]metadata.Movie, int) {
	// Words only: people leave out a name's colon or full stop.
	plain := func(n string) string { return strings.Join(mediafiles.FoldWords(n), " ") }
	want := plain(term)
	// A year at the end has its own search (WithYearMovies).
	if _, _, year := mediafiles.SplitYear(term); year || want == "" || read == nil {
		return ms, 0
	}
	is := func(n string) bool { return plain(n) == want }
	holds := func(n string) bool { return strings.Contains(plain(n), want) }
	named := func(m metadata.Movie) bool { return is(m.Name) || slices.ContainsFunc(m.OtherNames, is) }
	found := make([]bool, len(ms))
	known, titled := false, -1 // titled: the votes of the best result titled so
	var ask []int
	for i, m := range ms {
		switch {
		case m.IDs["tmdb"] == "":
		case named(m):
			known = known || m.Votes >= aliasKnown
			if found[i] = !is(m.Name); !found[i] {
				titled = max(titled, m.Votes)
			}
		case len(ask) < aliasReads && !holds(m.Name) && !slices.ContainsFunc(m.OtherNames, holds):
			ask = append(ask, i)
		}
	}
	if !known && utf8.RuneCountInString(want) >= 4 {
		var wg sync.WaitGroup
		for _, i := range ask {
			wg.Go(func() {
				m, err := read(ctx, "tmdb:"+ms[i].IDs["tmdb"])
				found[i] = err == nil && named(m)
			})
		}
		wg.Wait()
	}
	var first, rest []metadata.Movie
	for i, m := range ms {
		if found[i] && m.Votes > titled {
			first = append(first, m)
		} else {
			rest = append(rest, m)
		}
	}
	slices.SortStableFunc(first, func(a, b metadata.Movie) int { return cmp.Compare(b.Votes, a.Votes) })
	return append(first, rest...), len(first)
}

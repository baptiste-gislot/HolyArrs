package sources

import (
	"context"
	"slices"
	"strings"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// wordsParam is the job param that holds the words a person typed for one
// hand search.
const wordsParam = "words"

// searchWords is the words a person typed for this search ("" for none).
func searchWords(r *jobs.Run) string {
	w, _ := r.Job.Params[wordsParam].(string)
	w, ok := mediafiles.CleanSearchWords(w)
	if !ok {
		return ""
	}
	return w
}

// withWords makes the typed words one more name of the title for this
// search only, so the Releases found under them are judged as the title's.
// Nothing is saved.
func withWords(ti *mediafiles.Title, words string) {
	if words != "" {
		ti.Aliases = append(slices.Clone(ti.Aliases), words)
	}
}

// pinWords sends the typed words instead of the title: no other names, no
// year and no ids, so every Source searches by exactly those words. A show
// keeps its season and episode.
func pinWords(q *Query, words string) {
	if words == "" {
		return
	}
	q.Title, q.Aliases, q.other, q.Year = words, nil, nameAsk{}, 0
	q.IMDb, q.TMDb, q.TVDB, q.TVMaze = "", 0, 0, 0
}

// searchTyped searches a show by a person's typed words alone first, since a
// pack may name only its range of episodes, and then with the season or episode
// number. The second request is left out when it would be the same one, the
// Source asked us to slow down, refused the sign-in or key, or has no room in
// its limit. One of the two answering is enough; only a Source asking us to slow down is paused then.
func (c *Client) searchTyped(ctx context.Context, q Query) (items []Item, slowed, err error) {
	bare := q
	bare.Season, bare.Episode, bare.Words = 0, "", ""
	items, _, err = c.search(ctx, bare)
	if slowsDown(err) || loginRefused(err) || c.sameAsk(bare, q) || !c.roomFor(1) {
		return items, nil, err
	}
	more, _, nerr := c.search(ctx, q)
	if nerr != nil && err != nil {
		return nil, nil, nerr
	}
	if slowsDown(nerr) {
		slowed = nerr
	}
	return append(items, more...), slowed, nil
}

// sameAsk says whether a built-in site gets the same request for two searches,
// as one searched by title alone does.
func (c *Client) sameAsk(a, b Query) bool {
	if c.cfg.Format != "site" {
		return false
	}
	if card := siteCard(c.cfg.Site); card != nil {
		return cardText(card, a) == cardText(card, b)
	}
	return siteText(a) == siteText(b)
}

// askSaved runs one extra search for each of the words saved on the title,
// sending them instead of the title as a hand search for them does. A hand
// search with typed words asks by none of them (see searchTyped).
func askSaved(ti mediafiles.Title, q Query, typed string, ask func(Query) error) error {
	if typed != "" {
		return nil
	}
	for _, w := range ti.SearchWords {
		if strings.EqualFold(w, q.Title) {
			continue
		}
		x := q
		pinWords(&x, w)
		if err := ask(x); err != nil {
			return err
		}
	}
	return nil
}

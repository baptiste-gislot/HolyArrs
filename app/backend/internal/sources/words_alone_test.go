package sources

import (
	"context"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

// typedSearches are the two hand searches that take typed words.
var typedSearches = map[string]func(*testing.T, showFix, map[string]any) domain.Job{
	"season": func(t *testing.T, f showFix, p map[string]any) domain.Job {
		p["version_id"] = f.verID
		return runKind(t, f.fixture, &Searcher{Store: f.s}, jobs.KindSearchSeason, &domain.Subject{Type: "part", ID: f.parts[1]}, p)
	},
	"episode": func(t *testing.T, f showFix, p map[string]any) domain.Job {
		return runKind(t, f.fixture, &Searcher{Store: f.s}, jobs.KindSearchSlot, &domain.Subject{Type: "slot", ID: f.slots["S01E02"]}, p)
	},
}

// A hand search with typed words asks by exactly those words first, so a pack
// named by its episodes alone is found for a season and for one episode, and
// then with the number (#3806).
func TestTypedWordsAreAlsoAskedWithoutNumbers(t *testing.T) {
	const words, pack = "Copper Valley Latino", "Copper Valley Latino - 01-03 [720p]"
	for name, search := range typedSearches {
		t.Run(name, func(t *testing.T) {
			// The site finds the pack by its words; a season number hides it.
			ts := &tvServer{answer: func(q url.Values) []string {
				if q.Get("q") == words && q.Get("season") == "" {
					return []string{pack}
				}
				return nil
			}}
			f := seedShow(t, ts.start(t), nil)
			// The pack counts its episodes from 1.
			exec(t, f.fixture, `UPDATE items SET numbers = json_set(numbers, '$.absolute', numbers->>'$.episode') WHERE numbers->>'$.season' = 1`)
			j := search(t, f, map[string]any{"by_hand": true, "choose": false, wordsParam: words})
			if j.State != "done" {
				t.Fatalf("job %s %+v", j.State, j.Error)
			}
			if len(ts.queries) != 2 || ts.queries[0].Get("season") != "" || ts.queries[0].Get("ep") != "" || ts.queries[1].Get("season") != "1" ||
				ts.queries[0].Get("q") != words || ts.queries[1].Get("q") != words {
				t.Fatalf("want the words alone and then with the number, asked %v", ts.queries)
			}
			var matched int
			if err := f.s.Read().QueryRow(`SELECT count(*) FROM releases WHERE job_id = ? AND name = ? AND json_array_length(matched_slot_ids) > 0`, j.ID, pack).Scan(&matched); err != nil {
				t.Fatal(err)
			}
			if matched != 1 {
				t.Fatalf("the pack is not listed for the show (result %v)", j.Result)
			}
		})
	}
}

// One of the two requests answering is enough: the one with the number is not
// sent when the limit has no room or the Source asked to slow down or refused the key, and only
// both failing or a Source asking to slow down pauses it.
func TestTypedWordsOneAnswerIsEnough(t *testing.T) {
	for name, c := range map[string]struct {
		limit, words, number int // the limit, and the status each request gets
		asks, listed         int
		paused               string // why, empty when it is not
	}{
		"one search left":    {limit: 2, words: 200, number: 200, asks: 1, listed: 1}, // the capabilities request uses one
		"number fails":       {words: 200, number: 500, asks: 2, listed: 1},
		"number: slow down":  {words: 200, number: 429, asks: 2, listed: 1, paused: KindRateLimited},
		"words fail":         {words: 500, number: 200, asks: 2, listed: 1},
		"words: slow down":   {words: 429, number: 200, asks: 1, paused: KindRateLimited},
		"both fail":          {words: 500, number: 500, asks: 2, paused: KindDown},
		"words: key refused": {words: 401, number: 500, asks: 1, paused: KindLoginRefused},
	} {
		for kind, search := range typedSearches {
			t.Run(name+", "+kind, func(t *testing.T) {
				var asks atomic.Int32
				srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Query().Get("t") == "caps" {
						_, _ = w.Write([]byte(tvCaps))
						return
					}
					asks.Add(1)
					status := c.words
					if r.URL.Query().Get("season") != "" {
						status = c.number
					}
					w.WriteHeader(status)
					if status == 200 {
						_, _ = w.Write([]byte(tvRSS("Copper Valley Latino - 01-03 [720p]")))
					}
				})
				f := seedShow(t, srv.URL+"/api", nil)
				if c.limit > 0 {
					exec(t, f.fixture, `UPDATE sources SET limits = json_object('searches_per_window', ?, 'window_seconds', 86400)`, c.limit)
				}
				j := search(t, f, map[string]any{"by_hand": true, "choose": false, wordsParam: "Copper Valley Latino"})
				var why string
				var listed int
				if err := f.s.Read().QueryRow("SELECT CASE state WHEN 'paused' THEN pause_reason ELSE '' END, (SELECT count(*) FROM releases WHERE job_id = ?) FROM sources", j.ID).Scan(&why, &listed); err != nil {
					t.Fatal(err)
				}
				if int(asks.Load()) != c.asks || listed != c.listed || why != c.paused {
					t.Fatalf("job %s, %d asks, %d listed, paused %q", j.State, asks.Load(), listed, why)
				}
			})
		}
	}
}

// A site searched by title alone is sent one request, not the same one twice,
// and a movie gets no extra search.
func TestTypedWordsSameRequestOnce(t *testing.T) {
	var asks atomic.Int32
	srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		asks.Add(1)
		_, _ = w.Write([]byte(tvRSS("Copper Valley Latino - 05")))
	})
	q := Query{Title: "Copper Valley Latino", TV: true, Season: 1, Episode: "2", Words: "S01E02", typed: true}
	for _, k := range []struct {
		site string
		show bool
		want int32
	}{{"acgrip", true, 1}, {"nyaa", true, 2}, {"nyaa", false, 1}} {
		asks.Store(0)
		q.TV = k.show
		c := New(Config{URL: srv.URL, Format: "site", Site: k.site, AllowLocal: true})
		_, _, _ = c.searchNamed(context.Background(), q, 0)
		if got := asks.Load(); got != k.want {
			t.Errorf("%s, show %v: %d requests, want %d", k.site, k.show, got, k.want)
		}
	}
}

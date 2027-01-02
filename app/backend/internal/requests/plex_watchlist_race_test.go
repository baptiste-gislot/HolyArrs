package requests

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

type heldLookups struct {
	arrived chan struct{}
	let     chan struct{}
}

func (h heldLookups) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasPrefix(r.URL.Path, "/library/metadata/") {
		h.arrived <- struct{}{}
		<-h.let
	}
	return http.DefaultTransport.RoundTrip(r)
}

// A scheduled read and one queued by saving the switches can start together.
// One person's reads act one after the other, so the later one cannot note "held by the
// weekly limit" over an entry the first has just asked for.
func TestWatchlistReadsActOneAtATime(t *testing.T) {
	r, f, w := watchRig(t)
	ctx := context.Background()
	if err := SaveWatchlistSwitches(ctx, r.st, r.ana.UserID, WatchlistSwitches{Movies: true}); err != nil {
		t.Fatal(err)
	}
	one := 1
	if err := SetPersonLimit(ctx, r.st, r.ana.UserID, PersonLimit{Movies: &one}); err != nil {
		t.Fatal(err)
	}
	// The first entry has no ids, so acting on it starts with a lookup.
	f.set("tok-ana",
		map[string]any{"ratingKey": "k-orchard", "type": "movie", "title": "Quiet Orchard", "hidden_guid": "tmdb://900003"},
		plexMovie("k-salt", "Salt Choir", 2021, "tmdb://900005"))
	held := heldLookups{arrived: make(chan struct{}, 8), let: make(chan struct{})}
	w.HTTP = &http.Client{Transport: held}
	done := make(chan error, 2)
	read := func() {
		_, err := w.Pass(ctx, r.ana.UserID)
		done <- err
	}
	go read()
	<-held.arrived
	go read()
	select {
	case <-held.arrived:
		t.Error("a second read acted on the list while the first was still at it")
	case <-time.After(500 * time.Millisecond):
	}
	// Another person's read does not wait for this one.
	if err := SaveWatchlistSwitches(ctx, r.st, r.bo.UserID, WatchlistSwitches{Movies: true}); err != nil {
		t.Fatal(err)
	}
	f.set("tok-bo", plexMovie("k-paper", "Paper Harbour", 2023, "tmdb://900002"))
	other := make(chan error, 1)
	go func() {
		_, err := w.Pass(ctx, r.bo.UserID)
		other <- err
	}()
	select {
	case err := <-other:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("another person's read waited for the first")
	}
	close(held.let)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if got := itemStates(t, r, r.ana.UserID); got["k-orchard"] != WatchAsked || got["k-salt"] != WatchLimit {
		t.Fatalf("entries %v", got)
	}
}

package sources

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/outbound"
)

// failOnce rests the Source with its wait over, runs a feed check, which tries it
// again, and returns it.
func failOnce(t *testing.T, f fixture) domain.Source {
	t.Helper()
	outbound.Reset() // the wait before a next try outlasts the circuit breaker's
	return failAtOnce(t, f)
}

// failAtOnce is failOnce with the circuit breaker as the last try left it.
func failAtOnce(t *testing.T, f fixture) domain.Source {
	t.Helper()
	exec(t, f, `UPDATE sources SET state = 'paused', pause_reason = 'down', paused_until = ?`, database.FormatTime(time.Now().Add(-time.Second)))
	runKind(t, f, &Searcher{Store: f.s}, jobs.KindFeedCheck, nil, nil)
	var src domain.Source
	if err := database.Get(context.Background(), f.s.Read(), "sources", f.srcID, &src); err != nil {
		t.Fatal(err)
	}
	if src.State != "paused" || src.PausedUntil == nil {
		t.Fatalf("not paused: %q %v", src.State, src.PausedUntil)
	}
	return src
}

func pausedLines(t *testing.T, f fixture) (n int) {
	t.Helper()
	if err := f.s.ReadEvents().QueryRow("SELECT count(*) FROM events WHERE kind = 'source_paused'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// After a long outage the Source is tried again within minutes (#3737), and
// the outage neither fills History nor lengthens a later failure's wait.
func TestOutageLeavesNoLongWait(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	f := seed(t, "http://"+addr)

	var src domain.Source
	for range 12 {
		src = failOnce(t, f)
	}
	if left := time.Until(*src.PausedUntil); left > Backoff(unreachedMost) {
		t.Errorf("waits %s after an outage, want at most %s", left.Round(time.Second), Backoff(unreachedMost))
	}
	if n := pausedLines(t, f); n != unreachedMost {
		t.Errorf("%d History lines for one outage, want %d", n, unreachedMost)
	}

	// The same address answers again, with one error of its own.
	ln, err = net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("the port was taken meanwhile: %v", err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	defer srv.Close()
	src = failOnce(t, f)
	if left := time.Until(*src.PausedUntil); left > Backoff(unreachedMost+1) {
		t.Errorf("one error after the outage waits %s, want at most %s", left.Round(time.Second), Backoff(unreachedMost+1))
	}
	if n := pausedLines(t, f); n != unreachedMost+1 {
		t.Errorf("%d History lines after the error, want %d", n, unreachedMost+1)
	}
}

// A Source that answers with errors keeps the growing wait.
func TestAnsweringSourceStillBacksOff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	defer srv.Close()
	f := seed(t, srv.URL)
	var src domain.Source
	for range 8 {
		src = failOnce(t, f)
	}
	if left := time.Until(*src.PausedUntil); left < Backoff(7) {
		t.Errorf("waits only %s after 8 errors", left.Round(time.Second))
	}
}

// Tries HolyArrs held back itself, one after another, do not add up.
func TestHeldBackTriesDoNotCount(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	outbound.Reset()
	f := seed(t, "http://"+addr)
	var src domain.Source
	for range 15 {
		src = failAtOnce(t, f)
	}
	if left := time.Until(*src.PausedUntil); left > Backoff(unreachedMost) {
		t.Errorf("waits %s, want at most %s", left.Round(time.Second), Backoff(unreachedMost))
	}
}

// Failures that were counted before an outage are kept, not lowered by it.
func TestOutageKeepsEarlierCount(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	f := seed(t, "http://"+addr)
	exec(t, f, `UPDATE sources SET state = 'paused', pause_reason = 'down', extra = json_set(extra, '$.failures', '9')`)
	src := failOnce(t, f)
	if n := pausedLines(t, f); n != 1 {
		t.Errorf("%d History lines for the new reason, want 1", n)
	}
	cause := src.Extra["cause"]
	for range 6 {
		src = failAtOnce(t, f) // some of these are held back
	}
	if src.Extra["cause"] != cause {
		t.Errorf("cause %q, want %q", src.Extra["cause"], cause)
	}
	if n := pausedLines(t, f); n != 1 {
		t.Errorf("%d History lines after more tries, want 1", n)
	}
	if src.Extra["failures"] != "9" {
		t.Errorf("failures %q, want 9", src.Extra["failures"])
	}
	if left := time.Until(*src.PausedUntil); left > Backoff(unreachedMost) {
		t.Errorf("waits %s", left.Round(time.Second))
	}
}

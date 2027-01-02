package sources

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/outbound"
)

func refusedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

// Try now pressed again and again while the address is down: it stays paused,
// and still says why, also when HolyArrs holds the call back (#3737).
func TestTryNowWhileDownStaysPaused(t *testing.T) {
	outbound.Reset()
	f := seed(t, "http://"+refusedAddr(t))
	s := &Searcher{Store: f.s}
	h := &Handlers{Store: f.s, Search: func() *Searcher { return s }}
	for i := 1; i <= 5; i++ {
		var src domain.Source
		if err := database.Get(t.Context(), f.s.Read(), "sources", f.srcID, &src); err != nil {
			t.Fatal(err)
		}
		h.runTest(httptest.NewRecorder(), httptest.NewRequest("POST", "/", nil), src, true)
		if err := database.Get(t.Context(), f.s.Read(), "sources", f.srcID, &src); err != nil {
			t.Fatal(err)
		}
		if src.State != "paused" || src.Extra["cause"] != "refused" {
			t.Fatalf("press %d: state %s, cause %q", i, src.State, src.Extra["cause"])
		}
	}
}

// An unanswered address cut off by a short time limit never got a connection,
// and one that connected and then said nothing did (#3737).
func TestUnreachedIsNeverConnected(t *testing.T) {
	outbound.Reset()
	cfg := Config{URL: "http://192.0.2.1:9696", Format: "torznab", Protocol: "torrent", AllowLocal: true, Timeout: time.Second}
	if _, err := New(cfg).Test(t.Context()); !unreached(err) {
		t.Errorf("unanswered: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close() // accepts nothing: the system completes the connection
	cfg.URL = "http://" + ln.Addr().String()
	if _, err := New(cfg).Test(t.Context()); err == nil || unreached(err) {
		t.Errorf("connected but silent: %v", err)
	}
}

// With its own proxy, a name the server could not look up just now is no
// connection, not a block (#3737).
func TestUnreachedNameServerWithProxy(t *testing.T) {
	outbound.Reset()
	proxy, _ := url.Parse("http://" + refusedAddr(t))
	c := New(Config{URL: "http://indexer.test/api", Format: "torznab", Protocol: "torrent", AllowLocal: true, Proxy: proxy, ProxyAllowLocal: true,
		resolve: func(context.Context, string) ([]net.IP, error) {
			return nil, &net.DNSError{Err: "server misbehaving", Name: "indexer.test", IsTemporary: true}
		}})
	if _, err := c.Test(t.Context()); !unreached(err) {
		t.Fatalf("%v", err)
	}
}

// What answered, or broke off after connecting, is no outage: a proxy that
// refuses, a certificate nobody trusts (#3737).
func TestUnreachedIsNotAnAnswer(t *testing.T) {
	outbound.Reset()
	for _, code := range []int{http.StatusForbidden, http.StatusProxyAuthRequired, http.StatusBadGateway} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
		defer srv.Close()
		proxy, _ := url.Parse(srv.URL)
		_, err := New(Config{URL: "http://127.0.0.1:1/api", Format: "torznab", Protocol: "torrent", AllowLocal: true, Proxy: proxy, ProxyAllowLocal: true}).Test(t.Context())
		if err == nil || unreached(err) {
			t.Errorf("proxy answered %d: %v", code, err)
		}
	}
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	_, err := New(Config{URL: srv.URL, Format: "torznab", Protocol: "torrent", AllowLocal: true}).Test(t.Context())
	if err == nil || unreached(err) {
		t.Errorf("untrusted certificate: %v", err)
	}
}

// Long after the start, without a feed check: a Source no connection could be
// made to is tried as soon as its wait is over and works again. One that
// answers with errors is not asked (#3737).
func TestOutageEndsWithoutFeedCheck(t *testing.T) {
	outbound.Reset()
	addr := refusedAddr(t)
	f := seed(t, "http://"+addr)
	failAtOnce(t, f)
	s := &Searcher{Store: f.s}
	var calls atomic.Int32
	status := http.StatusBadGateway
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`<caps><searching><search available="yes" supportedParams="q"/></searching></caps>`))
	}))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("the port was taken meanwhile: %v", err)
	}
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	defer srv.Close()
	look := func(over bool, wantCalls int32, wantState string) {
		t.Helper()
		if over {
			exec(t, f, `UPDATE sources SET paused_until = ?`, database.FormatTime(time.Now().Add(-time.Second)))
		}
		if err := s.RetryStartup(t.Context()); err != nil {
			t.Fatal(err)
		}
		var src domain.Source
		if err := database.Get(t.Context(), f.s.Read(), "sources", f.srcID, &src); err != nil {
			t.Fatal(err)
		}
		if calls.Load() != wantCalls || src.State != wantState {
			t.Fatalf("%d calls, want %d; state %s, want %s", calls.Load(), wantCalls, src.State, wantState)
		}
	}
	look(false, 0, "paused") // the wait is not over
	look(true, 1, "paused")  // it answers now, with an error
	look(true, 1, "paused")  // so it is left to the feed check, as before
	status = http.StatusOK
	exec(t, f, `UPDATE sources SET extra = json_set(extra, '$.unreached', '1')`)
	look(true, 2, "enabled")
}

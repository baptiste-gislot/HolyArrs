package downloads

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

// nzbRPC answers listgroups, history and status like NZBGet and counts the calls.
type nzbRPC struct {
	mu      sync.Mutex
	calls   map[string]int
	groups  []map[string]any
	history []map[string]any
}

func (f *nzbRPC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Method string `json:"method"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[in.Method]++
	var res any = []map[string]any{}
	switch in.Method {
	case "listgroups":
		res = f.groups
	case "history":
		res = f.history
	case "status":
		res = map[string]any{"DownloadRateLo": 1024}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.1", "result": res})
}

// The reader must list every NZBGet job through the queue and history reads, never List. With the outside setting off only the Downloader's category shows.
func TestSync_NzbgetListsEveryJob(t *testing.T) {
	f := &nzbRPC{calls: map[string]int{},
		groups: []map[string]any{
			{"NZBID": 1, "NZBName": "A", "Category": "movies", "FileSizeLo": 100, "RemainingSizeLo": 50, "Status": "DOWNLOADING"},
			{"NZBID": 2, "NZBName": "B", "Category": "tv_shows", "FileSizeLo": 100, "RemainingSizeLo": 100, "Status": "PAUSED"},
		},
		history: []map[string]any{
			{"NZBID": 3, "NZBName": "C", "Category": "movies", "Status": "FAILURE/BAD", "MarkStatus": "BAD"},
			{"NZBID": 4, "NZBName": "D", "Category": "music", "Status": "SUCCESS/ALL"},
		}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	for _, c := range []struct {
		setting string
		want    int
	}{{"", 4}, {"false", 2}} {
		e := NewNZBGet(srv.URL, "u", "p", nil)
		s, d := nzbRig(t, e, c.setting)
		if err := s.read(context.Background(), d); err != nil {
			t.Fatal(err)
		}
		items := s.Store.Current(d.ID).Items
		if len(items) != c.want {
			t.Fatalf("setting %q: %d items, want %d", c.setting, len(items), c.want)
		}
		if c.setting == "" && (items["nzbid-3"].State != StateFailed || items["nzbid-2"].State != StatePaused || items["nzbid-1"].Speed != 1024) {
			t.Fatalf("items %+v", items)
		}
	}
	if f.calls["listgroups"] == 0 || f.calls["history"] == 0 || f.calls["status"] == 0 {
		t.Fatalf("calls %v", f.calls)
	}
	if Cadence("nzbget", 0, true, false, 5*time.Second, 30*time.Second) != Cadence("sabnzbd", 0, true, false, 5*time.Second, 30*time.Second) {
		t.Fatal("NZBGet follows SABnzbd's cadence")
	}
}

// slowNZB answers like nzbRPC, but its history starts at once and ends after wait.
func slowNZB(f *nzbRPC, wait time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if bytes.Contains(body, []byte(`"history"`)) {
			_, _ = w.Write([]byte(" "))
			w.(http.Flusher).Flush()
			select {
			case <-time.After(wait):
			case <-r.Context().Done():
				return
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		f.ServeHTTP(w, r)
	}
}

// NZBGet sends its whole history each time, which a slow machine or a long
// history can stretch past the deadline of a short read.
func TestSync_NzbgetSlowHistoryIsRead(t *testing.T) {
	f := &nzbRPC{calls: map[string]int{}, groups: []map[string]any{}, history: []map[string]any{{"NZBID": 3, "NZBName": "C", "Category": "movies", "Status": "SUCCESS/ALL"}}}
	srv := httptest.NewServer(slowNZB(f, callTimeout+500*time.Millisecond))
	defer srv.Close()
	s, d := nzbRig(t, NewNZBGet(srv.URL, "", "", nil), "")
	if err := s.read(context.Background(), d); err != nil {
		t.Fatalf("slow history: %v", err)
	}
	if n := len(s.Store.Current(d.ID).Items); n != 1 {
		t.Fatalf("%d items, want 1", n)
	}
}

// While a slow NZBGet is read again its last read must stay fresh. Otherwise the
// Manager reads NZBGet itself, and its sync of every Downloader waits for that.
func TestSync_NzbgetSlowReadStaysFresh(t *testing.T) {
	const took = 500 * time.Millisecond
	f := &nzbRPC{calls: map[string]int{}, groups: []map[string]any{}, history: []map[string]any{}}
	srv := httptest.NewServer(slowNZB(f, took))
	defer srv.Close()
	s, d := nzbRig(t, NewNZBGet(srv.URL, "", "", nil), "")
	m := s.Manager.(*Manager)
	m.Active, m.Idle = 20*time.Millisecond, 20*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.poll(ctx, d.ID, make(chan struct{}, 1)) }()
	defer func() { cancel(); <-done }()
	waitUntil(t, "the first read", func() bool { return s.Store.View(d.ID).Fresh })
	for end := time.Now().Add(5 * took); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if v := s.Store.View(d.ID); !v.Fresh {
			t.Fatalf("not fresh %v after the last read", time.Since(v.ReadAt))
		}
	}
}

// nzbRig builds a reader over a fake NZBGet.
func nzbRig(t *testing.T, e Engine, outside string) (*Sync, domain.Downloader) {
	t.Helper()
	s, d := sabRig(t, nil, outside)
	d.Adapter = "nzbget"
	d.Category = "movies"
	s.Manager = &Manager{Store: s.DB, Active: time.Second, Idle: time.Second, HealthEvery: time.Hour,
		Engine: func(domain.Downloader) (Engine, error) { return e, nil }}
	return s, d
}

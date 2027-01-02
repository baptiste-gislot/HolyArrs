package downloads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/doctor"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

func TestNZBGetHistoryOver8MiB(t *testing.T) {
	pad := strings.Repeat("x", 9000)
	const count = 1000 // > 9 MiB JSON array
	marker := "nzbget-large-history-marker"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Method string `json:"method"`
			ID     any    `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch in.Method {
		case "listgroups":
			_, _ = w.Write([]byte(`{"version":"1.1","id":1,"result":[]}`))
		case "history":
			_, _ = w.Write([]byte(`{"version":"1.1","id":1,"result":[`))
			for i := 1; i <= count; i++ {
				if i > 1 {
					_, _ = w.Write([]byte(","))
				}
				params := `[]`
				if i == count {
					params = fmt.Sprintf(`[{"Name":"%s","Value":"%s"}]`, nzbgetMarker, marker)
				}
				fmt.Fprintf(w, `{"NZBID":%d,"NZBName":"item-%d","Category":"movies","DestDir":"/dl/%s","Status":"SUCCESS/ALL","Parameters":%s}`, i, i, pad, params)
			}
			_, _ = w.Write([]byte(`]}`))
		default:
			_, _ = w.Write([]byte(`{"version":"1.1","id":1,"result":null}`))
		}
	}))
	defer srv.Close()

	n := NewNZBGet(srv.URL, "", "", nil)
	page, err := n.History(context.Background(), 0)
	if err != nil {
		t.Fatalf("History over 8 MiB failed: %v", err)
	}
	if len(page.Jobs) != count {
		t.Fatalf("History returned %d jobs, want %d", len(page.Jobs), count)
	}

	listed, err := n.List(context.Background(), "movies")
	if err != nil {
		t.Fatalf("List over 8 MiB failed: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != marker {
		t.Fatalf("List returned %+v, want marker %q", listed, marker)
	}
}

func TestNZBGetNoAuthOmitsAuthorizationHeader(t *testing.T) {
	var sawAuth atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			sawAuth.Store(true)
		}
		_, _ = w.Write([]byte(`{"version":"1.1","id":1,"result":"26.3"}`))
	}))
	defer srv.Close()

	n := NewNZBGet(srv.URL, "", "", nil)
	if _, err := n.Health(context.Background()); err != nil {
		t.Fatalf("Health failed: %v", err)
	}
	if sawAuth.Load() {
		t.Fatal("sent Authorization header when both username and password are empty")
	}
}

func TestNZBGetBodyReadErrorIsUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("response writer does not support hijack")
			return
		}
		conn, buf, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 500\r\n\r\n{\"version\":\"1.1\",\"result\":[")
		_ = buf.Flush()
		_ = conn.Close()
	}))
	defer srv.Close()

	n := NewNZBGet(srv.URL, "", "", nil)
	_, err := n.History(context.Background(), 0)
	if !errors.Is(err, errDownloaderUnavailable) {
		t.Fatalf("truncated body error = %v, want errDownloaderUnavailable", err)
	}

	htmlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body>not nzbget</body></html>"))
	}))
	defer htmlSrv.Close()

	_, err = NewNZBGet(htmlSrv.URL, "", "", nil).History(context.Background(), 0)
	var reply nzbgetReply
	if !errors.As(err, &reply) || reply.method != "history" || reply.msg != "the address did not answer like NZBGet" {
		t.Fatalf("html 200 error = %v, want nzbgetReply{history, the address did not answer like NZBGet}", err)
	}
}

// A web server in front that answers 400 to plain HTTP on its HTTPS port still
// gets the second look, so health keeps saying to use https.
func TestDownloaderFailedStillNamesHTTPSAfterHTTP400(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	plain := "http://" + strings.TrimPrefix(srv.URL, "https://")
	_, err := NewNZBGet(plain, "", "", nil).Health(context.Background())
	var status adapterHTTPError
	if !errors.As(err, &status) || status.status != http.StatusBadRequest {
		t.Fatalf("plain http on a TLS port = %v, want HTTP 400", err)
	}
	w, m := setup(t)
	id := w.addDownloader(t, &domain.Downloader{Name: "Front", Adapter: "nzbget", Protocol: "usenet", URL: plain, Priority: 5, AllowLocal: true})
	m.downloaderFailed(context.Background(), w.downloader(t, id), err)
	if got := w.downloader(t, id).LastError; got != doctor.Line(doctor.UseHTTPS) {
		t.Fatalf("health says %q, want the use-https line", got)
	}
}

// helloConn counts a connection whose first byte starts a TLS handshake.
type helloConn struct {
	net.Conn
	seen   bool
	hellos *atomic.Int32
}

func (c *helloConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && !c.seen {
		c.seen = true
		if p[0] == 0x16 {
			c.hellos.Add(1)
		}
	}
	return n, err
}

type helloListener struct {
	net.Listener
	hellos *atomic.Int32
}

func (l helloListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &helloConn{Conn: c, hellos: l.hellos}, nil
}

// NZBGet logs a warning for a TLS hello on its plain port, so none is sent once
// its reply came over HTTP.
func TestDownloaderFailedSendsNoTLSHelloAfterAReply(t *testing.T) {
	var hellos atomic.Int32
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.Listener = helloListener{srv.Listener, &hellos}
	srv.Start()
	defer srv.Close()
	w, m := setup(t)
	id := w.addDownloader(t, &domain.Downloader{Name: "Plain", Adapter: "nzbget", Protocol: "usenet", URL: srv.URL, Priority: 5, AllowLocal: true})
	for _, err := range []error{nzbgetReply{"history", "the address did not answer like NZBGet"}, errNZBGetCutOff} {
		m.downloaderFailed(context.Background(), w.downloader(t, id), err)
		if n := hellos.Load(); n != 0 {
			t.Fatalf("after %v: %d TLS hellos, want none", err, n)
		}
	}
	// Nothing answered: the second look runs, which shows the count works.
	m.downloaderFailed(context.Background(), w.downloader(t, id), errDownloaderUnavailable)
	deadline := time.Now().Add(2 * time.Second)
	for hellos.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if hellos.Load() == 0 {
		t.Fatal("no TLS hello when nothing answered")
	}
}

// Our own deadline running out halfway a reply is a cut-off reply; a call that
// was stopped is not NZBGet's fault.
func TestNZBGetDeadlineHalfwayIsACutOff(t *testing.T) {
	srv := httptest.NewServer(slowNZB(&nzbRPC{calls: map[string]int{}}, time.Minute))
	defer srv.Close()
	n := NewNZBGet(srv.URL, "", "", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := n.History(ctx, 0); !errors.Is(err, errNZBGetCutOff) {
		t.Fatalf("deadline halfway = %v, want a cut-off reply", err)
	}
	ctx, stop := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, stop)
	if _, err := n.History(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped halfway = %v, want context.Canceled", err)
	}
}

func TestNZBGetListOverTheCeiling(t *testing.T) {
	old := nzbgetMaxListReply
	nzbgetMaxListReply = 1 << 10
	t.Cleanup(func() { nzbgetMaxListReply = old })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"result":[{"NZBName":"` + strings.Repeat("x", 2<<10) + `"}]}`))
	}))
	defer srv.Close()
	_, err := NewNZBGet(srv.URL, "", "", nil).History(context.Background(), 0)
	var reply nzbgetReply
	if !errors.As(err, &reply) || reply.msg != "the reply was too large" {
		t.Fatalf("over the ceiling = %v", err)
	}
}

func TestNZBGetWrongValueSaysWhichField(t *testing.T) {
	for body, want := range map[string]string{
		`{"result":[{"NZBID":"a"}]}`: "invalid result, field NZBID",
		`{"result":{}}`:              "invalid result, field result",
		`{"result":null}`:            "empty result",
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		_, err := NewNZBGet(srv.URL, "", "", nil).History(context.Background(), 0)
		var reply nzbgetReply
		if !errors.As(err, &reply) || reply.msg != want {
			t.Errorf("%s = %v, want %q", body, err, want)
		}
		srv.Close()
	}
}

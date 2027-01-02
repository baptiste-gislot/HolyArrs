package requests

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"
	"github.com/HolyArrs/holyarrs/app/backend/internal/metadata"
)

// approverLines puts a live hub on s and reads what an approver is sent.
func approverLines(t *testing.T, s *Service) <-chan string {
	t.Helper()
	hub := webserver.NewLiveHub(webserver.LiveOptions{})
	srv := httptest.NewServer(hub.Handler(func(*http.Request) webserver.LiveViewer {
		return webserver.LiveViewer{UserID: 1, Approve: true}
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan string, 256)
	go func() {
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			out <- sc.Text()
		}
	}()
	for hub.Clients() != 1 {
		time.Sleep(5 * time.Millisecond)
	}
	s.Live = hub
	return out
}

// sawApproved waits a moment for the approved ask to reach the stream.
func sawApproved(lines <-chan string) bool {
	end := time.After(2 * time.Second)
	for {
		select {
		case l := <-lines:
			if strings.Contains(l, `"state":"approved"`) {
				return true
			}
		case <-end:
			return false
		}
	}
}

// onShow and onArtist run a hook as the add looks the title up.
type onShow struct {
	metadata.ShowProvider
	hook func(context.Context)
}

func (o onShow) Show(ctx context.Context, id string) (metadata.Show, error) {
	o.hook(ctx)
	return o.ShowProvider.Show(ctx, id)
}

type onArtist struct {
	metadata.ArtistProvider
	hook func(context.Context)
}

func (o onArtist) Artist(ctx context.Context, mbid string) (metadata.Artist, error) {
	o.hook(ctx)
	return o.ArtistProvider.Artist(ctx, mbid)
}

func TestTurnDownWhileAnApprovalAddsAShowOrArtist(t *testing.T) {
	// The Requests page knows this refusal by these words.
	if !strings.Contains(ErrAdding.Error(), "still being added") {
		t.Fatalf("the Requests page no longer knows %q", ErrAdding)
	}
	for kind, make := range map[string]func(*testing.T) (*rig, int64, func(func(context.Context))){
		"show": func(t *testing.T) (*rig, int64, func(func(context.Context))) {
			r := showRig(t)
			res, err := r.svc.AskShow(context.Background(), r.ana, "tmdb:100", []int{1})
			if err != nil {
				t.Fatal(err)
			}
			return r, res.Ask.ID, func(h func(context.Context)) {
				r.svc.Library.Shows = metadata.ShowSources{"tmdb": onShow{r.svc.Library.Shows["tmdb"], h}}
			}
		},
		"artist": func(t *testing.T) (*rig, int64, func(func(context.Context))) {
			r := musicRig(t)
			res, err := r.svc.AskArtist(context.Background(), r.ana, "mbid:"+mArtist, []string{mFirst})
			if err != nil {
				t.Fatal(err)
			}
			return r, res.Ask.ID, func(h func(context.Context)) {
				r.svc.Library.Artists = onArtist{r.svc.Library.Artists, h}
			}
		},
	} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			r, id, watch := make(t)
			live := approverLines(t, r.svc)
			tried, told := false, false
			var downErr error
			var left time.Duration
			watch(func(add context.Context) {
				a, err := get(ctx, r.st.Read(), id)
				if tried || err != nil || a.State != domain.AskApproved || a.TitleID != nil {
					return
				}
				tried = true
				told = sawApproved(live)
				if end, ok := add.Deadline(); ok {
					left = time.Until(end)
				}
				_, downErr = r.svc.TurnDown(ctx, id, r.luis, "no")
			})
			a, err := r.svc.Approve(ctx, id, r.luis, ApproveOptions{})
			r.svc.Wait()
			if err != nil || a.State != domain.AskApproved || a.TitleID == nil {
				t.Fatalf("approve: %v, %+v", err, a)
			}
			if !tried || !errors.Is(downErr, ErrAdding) {
				t.Fatalf("turned down while adding (tried %v): %v", tried, downErr)
			}
			if !told {
				t.Error("open pages were not told of the approval before the add")
			}
			// Well before a decline is let through, not just at the same moment.
			if left <= 0 || left > approveAddLimit-10*time.Second {
				t.Errorf("the add gives up in %v, a decline waits %v", left, approveAddLimit)
			}
		})
	}
}

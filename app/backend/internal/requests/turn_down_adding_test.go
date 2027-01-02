package requests

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/library"
	"github.com/HolyArrs/holyarrs/app/backend/internal/metadata"
)

// heldMovie answers a movie lookup only once released, as a slow metadata
// server does.
type heldMovie struct {
	metadata.Provider
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (h *heldMovie) Movie(ctx context.Context, id string) (metadata.Movie, error) {
	h.once.Do(func() { close(h.entered) })
	<-h.release
	return h.Provider.Movie(ctx, id)
}

func TestTurnDownWaitsWhileAnApprovalAddsTheMovie(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	res, err := r.svc.Ask(ctx, r.ana, "693134")
	if err != nil {
		t.Fatal(err)
	}
	held := &heldMovie{Provider: r.svc.Metadata, entered: make(chan struct{}), release: make(chan struct{})}
	r.svc.Metadata = held
	approved := make(chan error, 1)
	go func() {
		_, err := r.svc.Approve(ctx, res.Ask.ID, r.luis, ApproveOptions{})
		approved <- err
	}()
	select {
	case <-held.entered:
	case err := <-approved:
		t.Fatalf("the approval ended before it looked the movie up: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("the approval never looked the movie up")
	}
	_, downErr := r.svc.TurnDown(ctx, res.Ask.ID, r.luis, "no")
	close(held.release)
	if err := <-approved; err != nil {
		t.Fatalf("approve: %v", err)
	}
	r.svc.Wait()
	a, err := get(ctx, r.st.Read(), res.Ask.ID)
	if err != nil {
		t.Fatal(err)
	}
	tid, err := library.TitleByTMDB(ctx, r.st.Read(), "693134")
	if err != nil {
		t.Fatal(err)
	}
	if tid == 0 || a.State != domain.AskApproved {
		t.Errorf("the movie was added as title %d, and its request says %q", tid, a.State)
	}
	if !errors.Is(downErr, ErrAdding) {
		t.Errorf("turning down while the movie is added answered %v", downErr)
	}
}

func TestTurnDownAnApprovedAskThatWasNeverAdded(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	res, err := r.svc.Ask(ctx, r.ana, "693134")
	if err != nil {
		t.Fatal(err)
	}
	// As a restart in the middle of an approval leaves it.
	a := res.Ask
	when := r.clock
	a.State, a.DecidedBy, a.DecidedAt = domain.AskApproved, &r.luis.UserID, &when
	if err := r.st.Write(ctx, func(tx *sql.Tx) error { return database.Update(tx, "asks", &a, domain.System) }); err != nil {
		t.Fatal(err)
	}
	r.clock = when.Add(approveAddLimit - time.Second)
	if _, err := r.svc.TurnDown(ctx, a.ID, r.luis, ""); !errors.Is(err, ErrAdding) {
		t.Fatalf("just before the limit: %v", err)
	}
	r.clock = when.Add(approveAddLimit)
	got, err := r.svc.TurnDown(ctx, a.ID, r.luis, "")
	if err != nil || got.State != domain.AskTurnedDown {
		t.Fatalf("at the limit: %q, %v", got.State, err)
	}
	r.svc.Wait()
}

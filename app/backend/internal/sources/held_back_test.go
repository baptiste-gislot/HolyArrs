package sources

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/outbound"
)

// A try HolyArrs holds back itself during an outage neither counts nor changes
// the wait the Source already has.
func TestHeldBackTryChangesNothing(t *testing.T) {
	outbound.Reset()
	f := seed(t, "http://"+refusedAddr(t))
	src := failAtOnce(t, f)
	for range 2 {
		src = failAtOnce(t, f) // the third failure in a row starts the holding back
	}
	before := src.Extra["failures"]
	// failAtOnce leaves the wait over; a held-back try must not start a new one.
	src = failAtOnce(t, f)
	if src.Extra["failures"] != before || src.PausedUntil.After(time.Now()) || pausedLines(t, f) != 3 {
		t.Fatalf("failures %q -> %q, paused until %s, %d History lines", before, src.Extra["failures"], src.PausedUntil, pausedLines(t, f))
	}
}

// For a site that answers with errors a held-back try lengthens the wait, as
// it always did.
func TestHeldBackTryOfAnsweringSiteCounts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	defer srv.Close()
	outbound.Reset()
	f := seed(t, srv.URL)
	for i := 1; i <= 6; i++ {
		src := failAtOnce(t, f)
		if left := time.Until(*src.PausedUntil); src.Extra["failures"] != strconv.Itoa(i) || left < Backoff(i)-time.Minute/2 {
			t.Fatalf("try %d: failures %q, waits %s", i, src.Extra["failures"], left.Round(time.Second))
		}
	}
}

package downloads

import (
	"context"
	"testing"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

// The clean-up itself, through the real Aria2 engine and the fake aria2.
func TestSeedCleanupAsksAria2(t *testing.T) {
	two, mins := 2.0, 4320
	for _, c := range []struct {
		name, goal string
		sent       *domain.SeedGoal
		times      int64
		status     string
		fault      bool
		removed    bool
		said       int
	}{
		{"old, time goal, stopped", `{"minutes":4320}`, nil, 1, "complete", false, false, 1},
		{"new, time goal, stopped", `{"minutes":4320}`, &domain.SeedGoal{Minutes: &mins}, 0, "complete", false, true, 0},
		{"new, both, stopped by time", `{"ratio":2,"minutes":4320}`, &domain.SeedGoal{Ratio: &two, Minutes: &mins}, 1, "complete", false, true, 0},
		{"new, ratio, nothing seeded", `{"ratio":2}`, &domain.SeedGoal{Ratio: &two}, 0, "complete", false, false, 1},
		{"old, both, stopped past ratio", `{"ratio":0.5,"minutes":4320}`, nil, 1, "complete", false, true, 0},
		{"old, both, seeding past ratio", `{"ratio":0.5,"minutes":4320}`, nil, 1, "active", false, true, 0},
		{"new, time goal, aria2 silent once", `{"minutes":4320}`, &domain.SeedGoal{Minutes: &mins}, 0, "complete", true, false, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, m, id, _ := seededDownload(t, "aria2", `{}`, Job{Detail: "complete"})
			sourceGoal(t, w, c.goal)
			f := &fakeAria2{opts: map[string]string{"seed-ratio": "1.0"}}
			a := NewAria2(startAria2(t, f), "", nil)
			h, err := a.Add(context.Background(), AddRequest{URL: a2Source(t, rtTorrentFile("Lab.mkv", []byte("x"))), Category: "holyarrs", AllowLocal: true, SeedGoal: c.sent})
			if err != nil {
				t.Fatal(err)
			}
			w.exec(t, "UPDATE downloads SET external_id = ?", h)
			f.mu.Lock()
			j := f.jobs[0]
			j.done = j.total
			j.status, j.seeder, j.up = c.status, c.status == "active", j.total*c.times
			f.optionFault = c.fault
			f.mu.Unlock()
			// Wrapped as the app wraps it.
			m.Engine = func(d domain.Downloader) (Engine, error) { return protectEngine(a, d, "test"), nil }
			m.Forget(w.download(t, id).DownloaderID)
			m.cleanSeeded(context.Background())
			if got := w.download(t, id).State == "cleaned"; got != c.removed {
				t.Errorf("removed %v, want %v", got, c.removed)
			}
			if n := countEvents(t, w, "download_seed_goal", id); n != c.said {
				t.Errorf("%d History lines, want %d", n, c.said)
			}
		})
	}
}

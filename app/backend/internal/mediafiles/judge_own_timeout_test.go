package mediafiles

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// latePattern runs out of time for its first `late` runs, then answers fits.
type latePattern struct {
	late, runs int
	fits       bool
}

func (p *latePattern) MatchString(string) (bool, error) {
	if p.runs++; p.runs <= p.late {
		return false, errors.New("match timeout")
	}
	return p.fits, nil
}

// TestSpecMatchTriesAgain: one timeout is not an answer. A quick pattern that
// ran out of time because the process was paused gets its real result on the
// next try; one that runs out of time on every try is listed, until the
// traits are set again.
func TestSpecMatchTriesAgain(t *testing.T) {
	t.Cleanup(func() { SetOwnTraits(nil) })
	for _, c := range []struct {
		late              int
		fits, hit, listed bool
		runs              int
	}{
		{0, true, true, false, 1},
		{1, true, true, false, 2},
		{1, false, false, false, 2},
		{specTries - 1, true, true, false, specTries},
		{specTries, true, false, true, specTries},
	} {
		SetOwnTraits(nil)
		p := &latePattern{late: c.late, fits: c.fits}
		s := ownSpec{OwnSpec: OwnSpec{Name: "late", Value: "late"}, re: p}
		hit := s.match("late", "name")
		_, listed := timedOut.Load("late|late")
		if hit != c.hit || listed != c.listed || p.runs != c.runs {
			t.Errorf("%d timeouts, then %v: hit %v, listed %v, %d runs; want %v, %v, %d", c.late, c.fits, hit, listed, p.runs, c.hit, c.listed, c.runs)
		}
		if SetOwnTraits(nil); s.match("late", "name") != c.fits {
			t.Errorf("%d timeouts: still not %v after the traits were set again", c.late, c.fits)
		}
	}
}

// TestSpecTimeoutRunsOnce: a pattern that ran out of time on every try is
// not run again, so an imported trait with a slow pattern pays for its
// tries once, not on every Release judged.
func TestSpecTimeoutRunsOnce(t *testing.T) {
	re, err := CompileSpecPattern("name", `^(a+)+$`)
	if err != nil {
		t.Fatal(err)
	}
	s := ownSpec{OwnSpec: OwnSpec{Name: "slow", Kind: "name", Value: `^(a+)+$`}, re: re}
	text := strings.Repeat("a", 40) + "!"
	if s.match("slow-trait-test", text) {
		t.Fatal("a timed-out pattern fits")
	}
	start := time.Now()
	for range 5 {
		if s.match("slow-trait-test", text) {
			t.Fatal("a timed-out pattern fits")
		}
	}
	if d := time.Since(start); d > specTimeout {
		t.Fatalf("the timed-out pattern ran again: 5 matches took %s", d)
	}
}

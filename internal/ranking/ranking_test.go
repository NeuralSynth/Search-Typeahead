package ranking_test

import (
	"math"
	"testing"
	"time"

	"typeahead/internal/ranking"
)

var base = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func fixed() time.Time { return base }

func TestBasicRankerIgnoresRecency(t *testing.T) {
	r := ranking.NewBasicRanker()
	if got := r.Score("q", 42, base.Add(-1000*time.Hour)); got != 42 {
		t.Fatalf("want 42, got %v", got)
	}
}

func TestDecayMatchesFormula(t *testing.T) {
	const lambda = 0.01
	r := ranking.NewDecayRanker(lambda, fixed)

	if got := r.Score("q", 100, base); got != 100 {
		t.Fatalf("no elapsed time: want 100, got %v", got)
	}

	want := 100 * math.Exp(-lambda*100)
	got := r.Score("q", 100, base.Add(-100*time.Hour))
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("100h decay: want %v, got %v", want, got)
	}
	if got/100 < 0.36 || got/100 > 0.37 { // ~63% lost after 100h at λ=0.01
		t.Fatalf("expected ~36.8%% retained, got %.3f", got/100)
	}
}

func TestDecayMonotonicInAge(t *testing.T) {
	r := ranking.NewDecayRanker(0.01, fixed)
	prev := math.Inf(1)
	for _, h := range []int{0, 1, 10, 100, 500} {
		s := r.Score("q", 1000, base.Add(-time.Duration(h)*time.Hour))
		if s >= prev {
			t.Fatalf("score not decreasing at %dh: %v >= %v", h, s, prev)
		}
		prev = s
	}
}

func TestDecayLetsRecentBeatStaleHigherCount(t *testing.T) {
	r := ranking.NewDecayRanker(0.01, fixed)
	stale := r.Score("old", 5000, base.Add(-500*time.Hour))
	fresh := r.Score("new", 1000, base.Add(-1*time.Hour))
	if fresh <= stale {
		t.Fatalf("fresh (%v) should outrank stale (%v)", fresh, stale)
	}
}

func TestDecayFutureTimestampClamped(t *testing.T) {
	r := ranking.NewDecayRanker(0.01, fixed)
	if got := r.Score("q", 50, base.Add(48*time.Hour)); got != 50 {
		t.Fatalf("future timestamp must not inflate score, got %v", got)
	}
}

package rd

import (
	"testing"
	"time"
)

func TestQoSAdapt(t *testing.T) {
	q := newQoSState()
	t0 := time.Now()
	// Cooldown from creation: no change in first 20 s.
	if got := q.observe(400, t0.Add(5*time.Second)); got != "" {
		t.Fatalf("cooldown violated: %s", got)
	}
	// Two high samples after cooldown step down clear->balanced.
	if got := q.observe(400, t0.Add(25*time.Second)); got != "" {
		t.Fatalf("one high sample stepped: %s", got)
	}
	if got := q.observe(400, t0.Add(30*time.Second)); got != TierBalanced {
		t.Fatalf("want balanced, got %q", got)
	}
	// Pinned mode never adapts.
	q.setMode(TierClear, nil, nil)
	for i := 0; i < 5; i++ {
		if got := q.observe(900, t0.Add(time.Duration(60+i*10)*time.Second)); got != "" {
			t.Fatalf("pinned adapted: %s", got)
		}
	}
	// Back to auto: six low samples step up (already clear: stay).
	q.setMode("auto", nil, nil)
	for i := 0; i < 8; i++ {
		if got := q.observe(30, t0.Add(time.Duration(200+i*10)*time.Second)); got != "" {
			t.Fatalf("stepped above clear: %s", got)
		}
	}
}

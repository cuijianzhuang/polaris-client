package rd

import (
	"context"
	"sync"
	"time"
)

// qosState is one hosted session's quality mode. Default is
// "auto": start at the clear tier (the pre-QoS fixed behaviour,
// right for LAN/direct paths) and adapt by media-path RTT. A
// controller-picked tier pins it until they pick "auto" again.
// Tier changes restart ffmpeg, so adaptation is deliberately
// slow: 5 s samples, step down after 2 high-RTT samples, step up
// after 6 low ones, 20 s cooldown between changes.
type qosState struct {
	mu         sync.Mutex
	mode       string // "auto" or a pinned tier
	tierIdx    int    // index into tierOrder
	highStreak int
	lowStreak  int
	lastChange time.Time
}

func newQoSState() *qosState {
	return &qosState{mode: "auto", tierIdx: len(tierOrder) - 1, lastChange: time.Now()}
}

func (q *qosState) setMode(mode string, qc QualityController, logf func(string, ...any)) {
	if mode != "auto" && !validTier(mode) {
		return
	}
	q.mu.Lock()
	q.mode = mode
	if mode != "auto" {
		for i, t := range tierOrder {
			if t == mode {
				q.tierIdx = i
			}
		}
	}
	q.highStreak, q.lowStreak = 0, 0
	q.lastChange = time.Now()
	tier := tierOrder[q.tierIdx]
	q.mu.Unlock()
	if logf != nil {
		logf("rd: quality mode -> %s (tier %s)", mode, tier)
	}
	if qc != nil && mode != "auto" {
		qc.SetQuality(tier)
	}
}

// observe folds one RTT sample; returns the tier to switch to,
// or "" to stay. Split from adapt for testability.
func (q *qosState) observe(rttMs int, now time.Time) string {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.mode != "auto" || rttMs < 0 {
		return ""
	}
	if now.Sub(q.lastChange) < 20*time.Second {
		return ""
	}
	if rttMs > 250 {
		q.highStreak++
		q.lowStreak = 0
	} else if rttMs < 80 {
		q.lowStreak++
		q.highStreak = 0
	} else {
		q.highStreak, q.lowStreak = 0, 0
	}
	if q.highStreak >= 2 && q.tierIdx > 0 {
		q.tierIdx--
		q.highStreak, q.lowStreak = 0, 0
		q.lastChange = now
		return tierOrder[q.tierIdx]
	}
	if q.lowStreak >= 6 && q.tierIdx < len(tierOrder)-1 {
		q.tierIdx++
		q.highStreak, q.lowStreak = 0, 0
		q.lastChange = now
		return tierOrder[q.tierIdx]
	}
	return ""
}

func (q *qosState) adapt(ctx context.Context, sess *Session, qc QualityController, logf func(string, ...any)) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			rtt, _ := sess.Stats()
			if tier := q.observe(rtt, time.Now()); tier != "" {
				if logf != nil {
					logf("rd: auto quality -> %s (rtt %d ms)", tier, rtt)
				}
				qc.SetQuality(tier)
			}
		}
	}
}

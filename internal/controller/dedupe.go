package controller

import (
	"sync"
	"time"
)

// dedupe remembers recent incidents so one failure gives one report, not one
// per reconcile. A pod is reconciled on every status change, so without this
// the same OOMKill would be reported many times.
type dedupe struct {
	mu     sync.Mutex
	ttl    time.Duration
	now    func() time.Time
	seenAt map[string]time.Time
}

func newDedupe(ttl time.Duration) *dedupe {
	return &dedupe{ttl: ttl, now: time.Now, seenAt: map[string]time.Time{}}
}

// firstSeen returns true the first time a key is seen within the TTL, and
// records it. Expired keys are dropped as a side effect.
func (d *dedupe) firstSeen(key string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	for k, t := range d.seenAt {
		if now.Sub(t) > d.ttl {
			delete(d.seenAt, k)
		}
	}
	if _, seen := d.seenAt[key]; seen {
		return false
	}
	d.seenAt[key] = now
	return true
}

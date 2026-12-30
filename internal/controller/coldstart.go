package controller

import (
	"sync"
	"time"
)

const (
	// coldStartRetry is how often a waiting incident asks the model again.
	coldStartRetry = 20 * time.Second
	// coldStartStale is when an incident that stopped asking no longer counts:
	// its pod is gone, or healthy again.
	coldStartStale = 3 * coldStartRetry
)

// coldStarts remembers the incidents that wait for a self-hosted model to
// start. Their number is a metric, which KEDA reads to start the GPU server.
type coldStarts struct {
	mu   sync.Mutex
	now  func() time.Time
	open map[string]coldStart
}

type coldStart struct{ since, lastAsked time.Time }

func newColdStarts() *coldStarts {
	return &coldStarts{now: time.Now, open: map[string]coldStart{}}
}

// waiting returns true when this incident already asked the model.
func (c *coldStarts) waiting(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dropStale()
	_, ok := c.open[key]
	return ok
}

// wait records one more attempt. It returns false, and forgets the incident,
// once it has waited for longer than limit.
func (c *coldStarts) wait(key string, limit time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	s, ok := c.open[key]
	if !ok {
		s.since = now
	}
	if now.Sub(s.since) >= limit {
		delete(c.open, key)
		return false
	}
	s.lastAsked = now
	c.open[key] = s
	return true
}

func (c *coldStarts) done(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.open, key)
}

func (c *coldStarts) count() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dropStale()
	return float64(len(c.open))
}

func (c *coldStarts) dropStale() {
	for k, s := range c.open {
		if c.now().Sub(s.lastAsked) > coldStartStale {
			delete(c.open, k)
		}
	}
}

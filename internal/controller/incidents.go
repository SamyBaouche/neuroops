package controller

import (
	"sync"
	"time"
)

// IncidentTracker remembers when each workload's incident started, so the
// RecoveryWatcher can measure the time to recovery (MTTR). It is shared by
// the PodWatcher, which opens incidents, and the RecoveryWatcher, which
// closes them. State is in memory: an operator restart forgets open
// incidents, which only loses MTTR samples, never safety.
type IncidentTracker struct {
	mu   sync.Mutex
	open map[string]incident
}

type incident struct {
	start      time.Time
	remediator string
}

// NewIncidentTracker returns an empty tracker.
func NewIncidentTracker() *IncidentTracker {
	return &IncidentTracker{open: map[string]incident{}}
}

// Open records an incident for a workload key (namespace/Kind/name). When one
// is already open, the earliest start is kept.
func (t *IncidentTracker) Open(key, remediator string, start time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.open[key]; ok {
		return
	}
	t.open[key] = incident{start: start, remediator: remediator}
	openIncidents.Set(float64(len(t.open)))
}

// Close removes the workload's incident and returns it, if any.
func (t *IncidentTracker) Close(key string) (start time.Time, remediator string, ok bool) {
	if t == nil {
		return time.Time{}, "", false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	inc, ok := t.open[key]
	if !ok {
		return time.Time{}, "", false
	}
	delete(t.open, key)
	openIncidents.Set(float64(len(t.open)))
	return inc.start, inc.remediator, true
}

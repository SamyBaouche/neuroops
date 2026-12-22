// Package audit writes one JSON line per remediation decision, including
// refusals, so every action NeuroOps took or declined can be reviewed later
// (kubectl logs ... | grep neuroops.audit, or shipped to a log store).
package audit

import (
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"
)

// Kind tags every line so audit records are easy to filter from other logs.
const Kind = "neuroops.audit"

// Change is one proposed edit.
type Change struct {
	Path string `json:"path"`
	From string `json:"from"`
	To   string `json:"to"`
}

// Record is one decision.
type Record struct {
	Time           time.Time `json:"time"`
	Kind           string    `json:"kind"`
	Policy         string    `json:"policy"`
	Mode           string    `json:"mode"`
	Remediator     string    `json:"remediator"`
	Namespace      string    `json:"namespace"`
	Workload       string    `json:"workload"`
	Container      string    `json:"container,omitempty"`
	Reason         string    `json:"reason"`
	Result         string    `json:"result"`
	Message        string    `json:"message"`
	PullRequestURL string    `json:"pullRequestURL,omitempty"`
	Changes        []Change  `json:"changes,omitempty"`
}

// Logger writes records as JSON lines. A nil *Logger discards records.
type Logger struct {
	mu  sync.Mutex
	w   io.Writer
	now func() time.Time
}

// New returns a Logger that writes to w.
func New(w io.Writer) *Logger { return &Logger{w: w, now: time.Now} }

// Log writes one record, filling Time and Kind.
func (l *Logger) Log(rec Record) error {
	if l == nil {
		return nil
	}
	rec.Kind = Kind
	if rec.Time.IsZero() {
		rec.Time = l.now().UTC()
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("marshal audit record: %w", err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := l.w.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("write audit record: %w", err)
	}
	return nil
}

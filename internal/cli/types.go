package cli

import "time"

// Incident groups the NeuroOps events about one workload and one remediator.
type Incident struct {
	ID          string    `json:"id"`
	Namespace   string    `json:"namespace"`
	Workload    string    `json:"workload"`
	Remediator  string    `json:"remediator"`
	Status      string    `json:"status"`
	Summary     string    `json:"summary"`
	Policy      string    `json:"policy,omitempty"`
	Mode        string    `json:"mode,omitempty"`
	PullRequest string    `json:"pullRequest,omitempty"`
	Count       int32     `json:"count"`
	FirstSeen   time.Time `json:"firstSeen"`
	LastSeen    time.Time `json:"lastSeen"`
	Timeline    []Entry   `json:"timeline,omitempty"`
	// Advice is the AI diagnosis: the cause first, then the steps to fix it.
	Advice []string `json:"advice,omitempty"`
}

// Entry is one event of an incident's timeline.
type Entry struct {
	Time    time.Time `json:"time"`
	Status  string    `json:"status"`
	Message string    `json:"message"`
}

// Policy is the summary of a RemediationPolicy shown by "policies".
type Policy struct {
	Name            string    `json:"name"`
	Mode            string    `json:"mode"`
	Namespaces      string    `json:"namespaces"`
	LastResult      string    `json:"lastResult,omitempty"`
	LastWorkload    string    `json:"lastWorkload,omitempty"`
	LastTime        time.Time `json:"lastTime,omitzero"`
	LastPullRequest string    `json:"lastPullRequest,omitempty"`
}

// Statuses of an incident.
const (
	statusReported  = "reported"
	statusDiagnosed = "diagnosed"
	statusPROpened  = "pr-opened"
	statusPRFailed  = "pr-failed"
	statusRefused   = "refused"
)

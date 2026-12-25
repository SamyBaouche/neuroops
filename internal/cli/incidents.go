// Package cli holds the logic of the kubectl-neuroops plugin: it turns the
// Kubernetes events and RemediationPolicy statuses written by the operator
// into incidents, and prints them as tables, JSON or an explanation.
package cli

import (
	"context"
	"fmt"
	"hash/fnv"
	"regexp"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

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

// statusByReason maps the operator's event reasons to a short status.
var statusByReason = map[string]string{
	"NeuroOpsRemediationPlanned": "reported",
	"NeuroOpsDiagnosis":          "diagnosed",
	"NeuroOpsPullRequestOpened":  "pr-opened",
	"NeuroOpsPullRequestFailed":  "pr-failed",
	"NeuroOpsRemediationRefused": "refused",
}

// reasonAdvice is the event that carries the AI diagnosis.
const reasonAdvice = "NeuroOpsAdvice"

var (
	// The operator writes "[remediator] summary (policy name, mode mode)".
	messageRE = regexp.MustCompile(`^\[([^\]]+)\] (.*) \(policy ([^,]+), mode ([^)]+)\)$`)
	prURLRE   = regexp.MustCompile(`https://github\.com/\S+/pull/\d+`)
)

// LoadIncidents lists the NeuroOps events in a namespace ("" for all) and
// groups them into incidents, most recent first.
func LoadIncidents(ctx context.Context, c client.Reader, namespace string) ([]Incident, error) {
	var events corev1.EventList
	if err := c.List(ctx, &events, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("listing events: %w", err)
	}
	return FromEvents(events.Items), nil
}

// FromEvents groups NeuroOps events by workload and remediator. Other events
// are ignored.
func FromEvents(events []corev1.Event) []Incident {
	byKey := map[string]*Incident{}
	advisedAt := map[string]time.Time{}
	for i := range events {
		ev := &events[i]
		status, ok := statusByReason[ev.Reason]
		if !ok && ev.Reason != reasonAdvice {
			continue
		}
		remediatorName, summary, policy, mode := "unknown", ev.Message, "", ""
		if m := messageRE.FindStringSubmatch(ev.Message); m != nil {
			remediatorName, summary, policy, mode = m[1], m[2], m[3], m[4]
		}
		workload := ev.InvolvedObject.Kind + "/" + ev.InvolvedObject.Name
		key := ev.InvolvedObject.Namespace + "/" + workload + "/" + remediatorName
		inc, found := byKey[key]
		if !found {
			inc = &Incident{ID: shortID(key), Namespace: ev.InvolvedObject.Namespace,
				Workload: workload, Remediator: remediatorName}
			byKey[key] = inc
		}
		last, first := eventTimes(ev)
		if ev.Reason == reasonAdvice {
			// Not a status: the decision has its own event.
			if !last.Before(advisedAt[key]) {
				inc.Advice, advisedAt[key] = strings.Split(summary, " || "), last
			}
			continue
		}
		inc.Count += max(ev.Count, 1)
		if inc.FirstSeen.IsZero() || first.Before(inc.FirstSeen) {
			inc.FirstSeen = first
		}
		inc.Timeline = append(inc.Timeline, Entry{Time: last, Status: status, Message: summary})
		if !last.Before(inc.LastSeen) {
			inc.LastSeen, inc.Status, inc.Summary, inc.Policy, inc.Mode = last, status, summary, policy, mode
		}
		if url := prURLRE.FindString(ev.Message); url != "" {
			inc.PullRequest = url
		}
	}

	out := make([]Incident, 0, len(byKey))
	for _, inc := range byKey {
		if inc.Status == "" { // the decision event expired before the advice
			continue
		}
		slices.SortFunc(inc.Timeline, func(a, b Entry) int { return a.Time.Compare(b.Time) })
		out = append(out, *inc)
	}
	slices.SortFunc(out, func(a, b Incident) int {
		if c := b.LastSeen.Compare(a.LastSeen); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// Find returns the incident whose ID starts with ref, or whose workload is
// ref ("Kind/name" or just "name").
func Find(incidents []Incident, ref string) (Incident, error) {
	var matches []Incident
	for _, inc := range incidents {
		name := inc.Workload[strings.Index(inc.Workload, "/")+1:]
		if strings.HasPrefix(inc.ID, ref) || inc.Workload == ref || name == ref {
			matches = append(matches, inc)
		}
	}
	switch len(matches) {
	case 0:
		return Incident{}, fmt.Errorf("no incident matches %q (try: kubectl neuroops incidents -A)", ref)
	case 1:
		return matches[0], nil
	default:
		ids := make([]string, 0, len(matches))
		for _, m := range matches {
			ids = append(ids, m.ID)
		}
		return Incident{}, fmt.Errorf("%q matches %d incidents (%s): use an ID", ref, len(matches),
			strings.Join(ids, ", "))
	}
}

// shortID is a stable 7-character display ID, like a short git SHA.
func shortID(key string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	return fmt.Sprintf("%016x", h.Sum64())[:7]
}

// eventTimes returns when an event last and first happened, falling back on
// the newer eventTime field and then on the creation time.
func eventTimes(ev *corev1.Event) (last, first time.Time) {
	last = ev.LastTimestamp.Time
	if last.IsZero() {
		last = ev.EventTime.Time
	}
	if last.IsZero() {
		last = ev.CreationTimestamp.Time
	}
	first = ev.FirstTimestamp.Time
	if first.IsZero() {
		first = last
	}
	return last, first
}

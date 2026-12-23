// Package dora computes the four DORA metrics from deployment pipeline runs:
// deployment frequency, lead time for changes, change failure rate and time
// to restore service.
//
// A deployment is a completed run of the main-branch delivery workflow. A
// successful run shipped a change; a failed run is a failed change. Service
// is restored by the first successful run after one or more failures.
package dora

import (
	"slices"
	"time"
)

// Run is one completed run of the delivery workflow on main.
type Run struct {
	SHA       string
	Success   bool
	CreatedAt time.Time
	// FinishedAt is when the run completed (the change reached the cluster).
	FinishedAt time.Time
}

// Metrics are the DORA metrics over one time window.
type Metrics struct {
	Window            time.Duration
	Deployments       int
	Failures          int
	DeploysPerDay     float64
	LeadTimeMedian    time.Duration
	ChangeFailureRate float64
	RestoreMedian     time.Duration
	// LeadTimeSamples and Restores say how many values the medians use: a
	// median of zero samples is reported as zero.
	LeadTimeSamples int
	Restores        int
}

// Compute returns the metrics for runs that finished in (now-window, now].
// leadStart maps a commit SHA to when the work on that change began (the
// first commit of its pull request); SHAs without an entry are left out of
// the lead time.
func Compute(runs []Run, leadStart map[string]time.Time, now time.Time, window time.Duration) Metrics {
	m := Metrics{Window: window}
	since := now.Add(-window)

	sorted := slices.Clone(runs)
	slices.SortFunc(sorted, func(a, b Run) int { return a.FinishedAt.Compare(b.FinishedAt) })

	var leads, restores []time.Duration
	var failingSince time.Time
	for _, r := range sorted {
		inWindow := r.FinishedAt.After(since) && !r.FinishedAt.After(now)
		if !r.Success {
			if failingSince.IsZero() {
				failingSince = r.FinishedAt
			}
			if inWindow {
				m.Failures++
			}
			continue
		}
		if inWindow {
			m.Deployments++
			if start, ok := leadStart[r.SHA]; ok && !start.After(r.FinishedAt) {
				leads = append(leads, r.FinishedAt.Sub(start))
			}
			if !failingSince.IsZero() {
				restores = append(restores, r.FinishedAt.Sub(failingSince))
			}
		}
		failingSince = time.Time{}
	}

	if total := m.Deployments + m.Failures; total > 0 {
		m.ChangeFailureRate = float64(m.Failures) / float64(total)
	}
	m.DeploysPerDay = float64(m.Deployments) / window.Hours() * 24
	m.LeadTimeMedian, m.LeadTimeSamples = median(leads), len(leads)
	m.RestoreMedian, m.Restores = median(restores), len(restores)
	return m
}

func median(d []time.Duration) time.Duration {
	if len(d) == 0 {
		return 0
	}
	s := slices.Clone(d)
	slices.Sort(s)
	mid := len(s) / 2
	if len(s)%2 == 1 {
		return s[mid]
	}
	return (s[mid-1] + s[mid]) / 2
}

// Package controller watches the cluster and reacts to failing workloads.
//
// The path of an incident, file by file:
//
//   - podwatcher.go: sees a failing pod, asks the remediators for a plan, reports it or opens the pull request
//   - guardrails.go: what a plan may not do, such as memory above the cap or too many pull requests
//   - advice.go, aicontext.go: what the AI advisor receives, and what is kept of its answer
//   - cost.go: what a memory change costs per month, for the reviewer
//   - dedupe.go: one report per incident, not one per event
//   - incidents.go: when each incident started
//   - recoverywatcher.go: sees the workload healthy again, and measures the time to recover
//
// Next to it:
//
//   - slo_controller.go: turns a ServiceLevelObjective into Prometheus alerts
//   - metrics.go: every metric of the operator
package controller

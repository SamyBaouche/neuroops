package controller

import (
	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

// Operator metrics, served on the manager's /metrics endpoint next to the
// controller-runtime ones. They answer the SRE questions: how often things
// break, what NeuroOps did about it, and how fast workloads recovered.
var (
	findingsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "neuroops_findings_total",
		Help: "Incidents detected, one per incident (deduplicated), by remediator.",
	}, []string{labelRemediator})

	remediationsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "neuroops_remediations_total",
		Help: "Remediation decisions by remediator, mode and result " +
			"(reported, diagnosed, refused, rate-limited, pr-opened, failed).",
	}, []string{labelRemediator, "mode", "result"})

	detectToPRSeconds = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "neuroops_detect_to_pr_seconds",
		Help:    "Time from detecting an incident to its pull request being open.",
		Buckets: []float64{0.5, 1, 2, 5, 10, 30, 60, 120, 300},
	}, []string{labelRemediator})

	mttrSeconds = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "neuroops_mttr_seconds",
		Help:    "Time from detecting an incident to the workload being fully available again.",
		Buckets: []float64{30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 14400},
	}, []string{labelRemediator})

	openIncidents = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "neuroops_open_incidents",
		Help: "Workloads with a detected incident that are not fully available yet.",
	})
)

func init() {
	metrics.Registry.MustRegister(findingsTotal, remediationsTotal, detectToPRSeconds, mttrSeconds, openIncidents)
}

// labelRemediator is the metric label naming the remediator.
const labelRemediator = "remediator"

package controller

import (
	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"

	"github.com/SamyBaouche/neuroops/pkg/remediator"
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
	}, []string{labelRemediator, "mode", labelResult})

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

	aiRequestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "neuroops_ai_requests_total",
		Help: "AI advisor requests by result (ok, error, budget: the monthly cap stopped the call, starting: the model is not running yet).",
	}, []string{labelResult})

	aiTokensTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "neuroops_ai_tokens_total",
		Help: "Tokens used by the AI advisor, by direction (input, output).",
	}, []string{"direction"})

	aiCostUSD = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "neuroops_ai_cost_usd_total",
		Help: "Estimated cost of the AI advisor in USD, from the configured token prices.",
	})

	aiDurationSeconds = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "neuroops_ai_duration_seconds",
		Help:    "Duration of AI advisor requests.",
		Buckets: []float64{0.5, 1, 2, 3, 5, 8, 13, 20, 30, 60},
	})

	aiChangesTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "neuroops_ai_changes_total",
		Help: "Changes proposed by the AI advisor: allowed, or refused by the allowlist.",
	}, []string{labelResult})

	openIncidents = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "neuroops_open_incidents",
		Help: "Workloads with a detected incident that are not fully available yet.",
	})
)

func init() {
	metrics.Registry.MustRegister(findingsTotal, remediationsTotal, detectToPRSeconds, mttrSeconds, openIncidents,
		aiRequestsTotal, aiTokensTotal, aiCostUSD, aiDurationSeconds, aiChangesTotal)
}

// RegisterWaiting publishes how many incidents wait for the AI model. KEDA
// starts the GPU server when it is above zero.
func RegisterWaiting(count func() float64) {
	metrics.Registry.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "neuroops_ai_waiting_incidents",
		Help: "Incidents that wait for a self-hosted AI model to start.",
	}, count))
}

// InitMetrics creates the series of each remediator at zero. Prometheus only
// sees increases between two samples: without this, the first incident after a
// start is missing from the dashboards.
func InitMetrics(remediators []remediator.Remediator) {
	for _, r := range remediators {
		findingsTotal.WithLabelValues(r.Name())
		detectToPRSeconds.WithLabelValues(r.Name())
		mttrSeconds.WithLabelValues(r.Name())
	}
}

// labelRemediator is the metric label naming the remediator.
const labelRemediator = "remediator"

// labelResult is the metric label naming the outcome.
const labelResult = "result"

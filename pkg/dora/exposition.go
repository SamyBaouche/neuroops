package dora

import (
	"fmt"
	"io"
	"strconv"
	"time"
)

// WindowLabel turns a window into the Prometheus label value, e.g. "7d".
func WindowLabel(w time.Duration) string {
	if days := w.Hours() / 24; days == float64(int(days)) {
		return strconv.Itoa(int(days)) + "d"
	}
	return w.String()
}

type family struct {
	name, help string
	value      func(Metrics) float64
	quantile   bool
}

var families = []family{
	{"dora_deployments", "Successful deployments to main in the window.",
		func(m Metrics) float64 { return float64(m.Deployments) }, false},
	{"dora_failed_deployments", "Failed deployment runs on main in the window.",
		func(m Metrics) float64 { return float64(m.Failures) }, false},
	{"dora_deployment_frequency_per_day", "Successful deployments per day over the window.",
		func(m Metrics) float64 { return m.DeploysPerDay }, false},
	{"dora_lead_time_seconds", "Median time from first commit of a change to its deployment.",
		func(m Metrics) float64 { return m.LeadTimeMedian.Seconds() }, true},
	{"dora_change_failure_ratio", "Failed deployment runs divided by all deployment runs.",
		func(m Metrics) float64 { return m.ChangeFailureRate }, false},
	{"dora_time_to_restore_seconds", "Median time from a failed deployment to the next successful one.",
		func(m Metrics) float64 { return m.RestoreMedian.Seconds() }, true},
}

// WriteText writes the metrics in the Prometheus text exposition format,
// one series per window, plus the time of the last successful refresh.
func WriteText(w io.Writer, windows []Metrics, lastRefresh time.Time, refreshErrors int) error {
	for _, f := range families {
		if _, err := fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n", f.name, f.help, f.name); err != nil {
			return err
		}
		for _, m := range windows {
			labels := fmt.Sprintf(`window=%q`, WindowLabel(m.Window))
			if f.quantile {
				labels += `,quantile="0.5"`
			}
			if _, err := fmt.Fprintf(w, "%s{%s} %g\n", f.name, labels, f.value(m)); err != nil {
				return err
			}
		}
	}
	_, err := fmt.Fprintf(w, "# HELP dora_last_refresh_timestamp_seconds Last successful read of the GitHub API.\n"+
		"# TYPE dora_last_refresh_timestamp_seconds gauge\ndora_last_refresh_timestamp_seconds %d\n"+
		"# HELP dora_refresh_errors_total Failed reads of the GitHub API.\n"+
		"# TYPE dora_refresh_errors_total counter\ndora_refresh_errors_total %d\n",
		lastRefresh.Unix(), refreshErrors)
	return err
}

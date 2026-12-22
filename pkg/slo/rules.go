// Package slo turns an availability SLO into Prometheus rules: recording
// rules for the error ratio over several windows, and the multi-window,
// multi-burn-rate alerts from the Google SRE workbook (chapter 5):
//
//	page   (critical): 14.4x over 1h and 5m, or 6x over 6h and 30m
//	ticket (warning):   3x over 1d and 2h,  or 1x over 3d and 6h
//
// A burn rate of 1 spends the whole error budget in exactly one window; 14.4
// spends 2% of a 30-day budget in one hour. Pairing a long and a short window
// keeps alerts precise and lets them stop soon after the problem is fixed.
package slo

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
)

// Windows are the error ratio windows the alerts need.
var Windows = []string{"5m", "30m", "1h", "2h", "6h", "1d", "3d"}

// burnAlert is one long/short window pair at a burn rate.
type burnAlert struct {
	rate        float64
	long, short string
}

var (
	pageAlerts   = []burnAlert{{14.4, "1h", "5m"}, {6, "6h", "30m"}}
	ticketAlerts = []burnAlert{{3, "1d", "2h"}, {1, "3d", "6h"}}
)

// Spec is what the rules are built from.
type Spec struct {
	// Name identifies the SLO in rule labels (slo="name").
	Name       string
	Namespace  string
	Service    string
	Objective  string // percent, e.g. "99.5"
	ErrorQuery string
	TotalQuery string
	// AlertLabels are added to both alerts.
	AlertLabels map[string]string
}

// ErrorBudget returns the allowed share of failed events for an objective in
// percent: "99.5" gives 0.005.
func ErrorBudget(objective string) (float64, error) {
	pct, err := strconv.ParseFloat(objective, 64)
	if err != nil {
		return 0, fmt.Errorf("objective %q is not a number", objective)
	}
	if pct <= 0 || pct >= 100 {
		return 0, fmt.Errorf("objective %q must be above 0 and below 100", objective)
	}
	return (100 - pct) / 100, nil
}

// Rule is one Prometheus recording or alerting rule.
type Rule struct {
	Record      string            `json:"record,omitempty"`
	Alert       string            `json:"alert,omitempty"`
	Expr        string            `json:"expr"`
	For         string            `json:"for,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// Group is a named list of rules.
type Group struct {
	Name  string `json:"name"`
	Rules []Rule `json:"rules"`
}

// RecordName is the recorded error ratio series for a window.
func RecordName(window string) string { return "slo:sli_error:ratio_rate" + window }

// Groups builds the recording and alerting rule groups for an SLO.
func Groups(s Spec) ([]Group, error) {
	budget, err := ErrorBudget(s.Objective)
	if err != nil {
		return nil, err
	}
	sloLabels := map[string]string{"slo": s.Name, "service": s.Service, "namespace": s.Namespace}

	recording := Group{Name: "slo-" + s.Name + "-recording"}
	for _, w := range Windows {
		recording.Rules = append(recording.Rules, Rule{
			Record: RecordName(w),
			Expr: fmt.Sprintf("(sum(rate(%s[%s])) or vector(0))\n/\nsum(rate(%s[%s]))",
				s.ErrorQuery, w, s.TotalQuery, w),
			Labels: sloLabels,
		})
	}
	recording.Rules = append(recording.Rules, Rule{
		Record: "slo:error_budget:ratio", Expr: num(budget), Labels: sloLabels,
	})

	alerts := Group{Name: "slo-" + s.Name + "-alerts", Rules: []Rule{
		alert(s, "SLOErrorBudgetBurnFast", "critical", "2m", pageAlerts, budget),
		alert(s, "SLOErrorBudgetBurnSlow", "warning", "15m", ticketAlerts, budget),
	}}
	return []Group{recording, alerts}, nil
}

func alert(s Spec, name, severity, forDuration string, pairs []burnAlert, budget float64) Rule {
	selector := fmt.Sprintf(`{slo=%q, namespace=%q}`, s.Name, s.Namespace)
	clauses := make([]string, 0, len(pairs))
	for _, p := range pairs {
		threshold := num(p.rate * budget)
		clauses = append(clauses, fmt.Sprintf("(%s%s > %s and %s%s > %s)",
			RecordName(p.long), selector, threshold, RecordName(p.short), selector, threshold))
	}
	labels := map[string]string{}
	maps.Copy(labels, s.AlertLabels)
	maps.Copy(labels, map[string]string{
		"severity": severity, "slo": s.Name, "service": s.Service, "namespace": s.Namespace,
	})
	speed := "fast: at this rate the monthly error budget is gone within days"
	if severity == "warning" {
		speed = "slowly: the monthly error budget will run out before the end of the window"
	}
	return Rule{
		Alert:  name,
		Expr:   strings.Join(clauses, "\nor\n"),
		For:    forDuration,
		Labels: labels,
		Annotations: map[string]string{
			"summary": fmt.Sprintf("%s is burning its %s%% availability error budget %s",
				s.Service, s.Objective, speed),
			"description": "Error ratio over the long window: {{ $value | humanizePercentage }}. " +
				"Burn-rate pairs: " + describe(pairs) + ".",
		},
	}
}

func describe(pairs []burnAlert) string {
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		parts = append(parts, fmt.Sprintf("%sx over %s and %s", num(p.rate), p.long, p.short))
	}
	return strings.Join(parts, ", or ")
}

// num formats a float without noise: 14.4*0.005 prints 0.072.
func num(f float64) string { return strconv.FormatFloat(f, 'g', 6, 64) }

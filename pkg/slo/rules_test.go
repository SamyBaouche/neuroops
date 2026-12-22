package slo

import (
	"strings"
	"testing"
)

func spec() Spec {
	return Spec{
		Name: "api-availability", Namespace: "shop", Service: "api", Objective: "99.5",
		ErrorQuery:  `http_requests_total{job="api",code=~"5.."}`,
		TotalQuery:  `http_requests_total{job="api"}`,
		AlertLabels: map[string]string{"team": "payments", "severity": "ignored"},
	}
}

func TestErrorBudget(t *testing.T) {
	for objective, want := range map[string]string{"99.5": "0.005", "99.9": "0.001", "95": "0.05"} {
		got, err := ErrorBudget(objective)
		if err != nil || num(got) != want {
			t.Errorf("ErrorBudget(%q) = %s, %v, want %s", objective, num(got), err, want)
		}
	}
	for _, bad := range []string{"0", "100", "abc", "-1"} {
		if _, err := ErrorBudget(bad); err == nil {
			t.Errorf("ErrorBudget(%q) should fail", bad)
		}
	}
}

func TestGroups(t *testing.T) {
	groups, err := Groups(spec())
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 2 {
		t.Fatalf("got %d groups, want recording + alerts", len(groups))
	}

	recording := groups[0]
	if len(recording.Rules) != len(Windows)+1 {
		t.Fatalf("recording rules = %d, want one per window plus the budget", len(recording.Rules))
	}
	first := recording.Rules[0]
	if first.Record != "slo:sli_error:ratio_rate5m" ||
		!strings.Contains(first.Expr, `sum(rate(http_requests_total{job="api",code=~"5.."}[5m])) or vector(0)`) ||
		!strings.Contains(first.Expr, `sum(rate(http_requests_total{job="api"}[5m]))`) {
		t.Errorf("first recording rule = %+v", first)
	}
	if first.Labels["slo"] != "api-availability" || first.Labels["namespace"] != "shop" {
		t.Errorf("recording labels = %v", first.Labels)
	}
	if budget := recording.Rules[len(recording.Rules)-1]; budget.Expr != "0.005" {
		t.Errorf("budget rule = %+v", budget)
	}

	fast, slow := groups[1].Rules[0], groups[1].Rules[1]
	// 99.5% gives a 0.5% budget: 14.4x = 0.072, 6x = 0.03, 3x = 0.015, 1x = 0.005.
	for _, want := range []string{
		`slo:sli_error:ratio_rate1h{slo="api-availability", namespace="shop"} > 0.072`,
		`slo:sli_error:ratio_rate5m{slo="api-availability", namespace="shop"} > 0.072`,
		`slo:sli_error:ratio_rate6h{slo="api-availability", namespace="shop"} > 0.03`,
		`slo:sli_error:ratio_rate30m{slo="api-availability", namespace="shop"} > 0.03`,
	} {
		if !strings.Contains(fast.Expr, want) {
			t.Errorf("fast burn misses %q:\n%s", want, fast.Expr)
		}
	}
	for _, want := range []string{"ratio_rate1d", "> 0.015", "ratio_rate3d", "> 0.005"} {
		if !strings.Contains(slow.Expr, want) {
			t.Errorf("slow burn misses %q:\n%s", want, slow.Expr)
		}
	}
	if fast.Alert != "SLOErrorBudgetBurnFast" || fast.Labels["severity"] != "critical" || fast.For != "2m" {
		t.Errorf("fast alert = %+v", fast)
	}
	if slow.Labels["severity"] != "warning" {
		t.Errorf("slow alert severity = %q", slow.Labels["severity"])
	}
	if fast.Labels["team"] != "payments" {
		t.Error("alertLabels must be kept")
	}
	if !strings.Contains(fast.Annotations["summary"], "api is burning its 99.5% availability error budget fast") ||
		!strings.Contains(fast.Annotations["description"], "14.4x over 1h and 5m") {
		t.Errorf("annotations = %v", fast.Annotations)
	}
}

func TestGroupsRejectsBadObjective(t *testing.T) {
	s := spec()
	s.Objective = "100"
	if _, err := Groups(s); err == nil {
		t.Fatal("a 100% objective has no error budget")
	}
}

package dora

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func at(h int) time.Time { return t0.Add(time.Duration(h) * time.Hour) }

func TestCompute(t *testing.T) {
	runs := []Run{
		{SHA: "a", Success: true, FinishedAt: at(0)},
		{SHA: "b", Success: false, FinishedAt: at(10)},
		{SHA: "c", Success: false, FinishedAt: at(11)},
		{SHA: "d", Success: true, FinishedAt: at(14)}, // restores after 4h
		{SHA: "e", Success: true, FinishedAt: at(20)},
		{SHA: "old", Success: true, FinishedAt: at(-24 * 40)}, // outside 30d
	}
	starts := map[string]time.Time{"a": at(-2), "d": at(12), "e": at(17)}
	m := Compute(runs, starts, at(24), 7*24*time.Hour)

	if m.Deployments != 3 || m.Failures != 2 {
		t.Fatalf("deployments=%d failures=%d, want 3 and 2", m.Deployments, m.Failures)
	}
	if got, want := m.ChangeFailureRate, 0.4; got != want {
		t.Errorf("change failure rate = %v, want %v", got, want)
	}
	if got, want := m.DeploysPerDay, 3.0/7; got != want {
		t.Errorf("deploys per day = %v, want %v", got, want)
	}
	// Lead times 2h, 2h, 3h: median 2h.
	if m.LeadTimeMedian != 2*time.Hour || m.LeadTimeSamples != 3 {
		t.Errorf("lead time = %v over %d, want 2h over 3", m.LeadTimeMedian, m.LeadTimeSamples)
	}
	if m.RestoreMedian != 4*time.Hour || m.Restores != 1 {
		t.Errorf("restore = %v over %d, want 4h over 1", m.RestoreMedian, m.Restores)
	}
}

func TestComputeFailureBeforeWindowStillRestores(t *testing.T) {
	runs := []Run{
		{SHA: "x", Success: false, FinishedAt: at(-30)},
		{SHA: "y", Success: true, FinishedAt: at(2)},
	}
	m := Compute(runs, nil, at(3), 24*time.Hour)
	if m.Failures != 0 || m.Deployments != 1 {
		t.Fatalf("failures=%d deployments=%d, want 0 and 1", m.Failures, m.Deployments)
	}
	if m.RestoreMedian != 32*time.Hour {
		t.Errorf("restore = %v, want 32h", m.RestoreMedian)
	}
}

func TestComputeEmpty(t *testing.T) {
	m := Compute(nil, nil, t0, 7*24*time.Hour)
	if m.Deployments != 0 || m.ChangeFailureRate != 0 || m.LeadTimeMedian != 0 {
		t.Errorf("empty input should give zeros, got %+v", m)
	}
}

func TestMedianEven(t *testing.T) {
	if got := median([]time.Duration{4, 1, 3, 2}); got != 2 {
		t.Errorf("median = %v, want 2", got)
	}
}

func TestWriteText(t *testing.T) {
	var buf bytes.Buffer
	ms := []Metrics{{Window: 7 * 24 * time.Hour, Deployments: 5, LeadTimeMedian: time.Minute}}
	if err := WriteText(&buf, ms, t0, 2); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		`dora_deployments{window="7d"} 5`,
		`dora_lead_time_seconds{window="7d",quantile="0.5"} 60`,
		`# TYPE dora_change_failure_ratio gauge`,
		"dora_refresh_errors_total 2",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestWindowLabel(t *testing.T) {
	if got := WindowLabel(30 * 24 * time.Hour); got != "30d" {
		t.Errorf("got %q", got)
	}
	if got := WindowLabel(90 * time.Minute); got != "1h30m0s" {
		t.Errorf("got %q", got)
	}
}

func TestGitHub(t *testing.T) {
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
	mux.HandleFunc("/repos/o/r/actions/workflows/ci-cd.yml/runs", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" || r.URL.Query().Get("branch") != "main" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		write(w, map[string]any{"workflow_runs": []map[string]any{
			{"head_sha": "s1", "conclusion": "success", "created_at": at(0), "updated_at": at(1)},
			{"head_sha": "s2", "conclusion": "failure", "created_at": at(2), "updated_at": at(3)},
			{"head_sha": "s3", "conclusion": "cancelled", "created_at": at(4), "updated_at": at(5)},
		}})
	})
	mux.HandleFunc("/repos/o/r/commits/s1/pulls", func(w http.ResponseWriter, _ *http.Request) {
		write(w, []map[string]any{{"number": 7}})
	})
	mux.HandleFunc("/repos/o/r/pulls/7/commits", func(w http.ResponseWriter, _ *http.Request) {
		write(w, []map[string]any{{"commit": map[string]any{"author": map[string]any{"date": at(-5)}}}})
	})
	mux.HandleFunc("/repos/o/r/commits/s2/pulls", func(w http.ResponseWriter, _ *http.Request) {
		write(w, []any{})
	})
	mux.HandleFunc("/repos/o/r/commits/s2", func(w http.ResponseWriter, _ *http.Request) {
		write(w, map[string]any{"commit": map[string]any{"author": map[string]any{"date": at(-1)}}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	g := &GitHub{BaseURL: srv.URL, Repo: "o/r", Workflow: "ci-cd.yml", Token: "tok"}
	runs, err := g.Runs(context.Background(), at(-48))
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 || !runs[0].Success || runs[1].Success {
		t.Fatalf("runs = %+v, want success then failure, cancelled dropped", runs)
	}
	starts, err := g.LeadStarts(context.Background(), []string{"s1", "s2", "s1"})
	if err != nil {
		t.Fatal(err)
	}
	if !starts["s1"].Equal(at(-5)) || !starts["s2"].Equal(at(-1)) {
		t.Errorf("starts = %v", starts)
	}
	if _, err := g.LeadStarts(context.Background(), []string{"missing"}); err == nil {
		t.Error("want an error for an unknown commit")
	}
}

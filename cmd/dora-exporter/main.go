// Command dora-exporter serves the four DORA metrics of a GitHub repository
// to Prometheus. It reads the delivery workflow's runs on main every few
// minutes and computes the metrics over 7 and 30 days.
package main

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/SamyBaouche/neuroops/pkg/dora"
)

var windows = []time.Duration{7 * 24 * time.Hour, 30 * 24 * time.Hour}

type exporter struct {
	gh       *dora.GitHub
	mu       sync.RWMutex
	metrics  []dora.Metrics
	last     time.Time
	failures int
}

func (e *exporter) refresh(ctx context.Context) error {
	now := time.Now()
	runs, err := e.gh.Runs(ctx, now.Add(-windows[len(windows)-1]))
	if err != nil {
		return err
	}
	shas := make([]string, 0, len(runs))
	for _, r := range runs {
		if r.Success {
			shas = append(shas, r.SHA)
		}
	}
	starts, err := e.gh.LeadStarts(ctx, shas)
	if err != nil {
		return err
	}
	metrics := make([]dora.Metrics, 0, len(windows))
	for _, w := range windows {
		metrics = append(metrics, dora.Compute(runs, starts, now, w))
	}
	e.mu.Lock()
	e.metrics, e.last = metrics, now
	e.mu.Unlock()
	slog.Info("refreshed", "runs", len(runs), "deployments_7d", metrics[0].Deployments)
	return nil
}

func (e *exporter) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	e.mu.RLock()
	var buf bytes.Buffer
	err := dora.WriteText(&buf, e.metrics, e.last, e.failures)
	e.mu.RUnlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = w.Write(buf.Bytes())
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	interval, err := time.ParseDuration(env("REFRESH_INTERVAL", "10m"))
	if err != nil {
		slog.Error("bad REFRESH_INTERVAL", "err", err)
		os.Exit(2)
	}
	e := &exporter{gh: &dora.GitHub{
		BaseURL:  env("GITHUB_API_URL", "https://api.github.com"),
		Repo:     env("GITHUB_REPOSITORY", "SamyBaouche/neuroops"),
		Workflow: env("DELIVERY_WORKFLOW", "ci-cd.yml"),
		Token:    os.Getenv("GITHUB_TOKEN"),
		HTTP:     &http.Client{Timeout: 30 * time.Second},
	}}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			if err := e.refresh(ctx); err != nil {
				e.mu.Lock()
				e.failures++
				e.mu.Unlock()
				slog.Error("refresh failed", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	mux := http.NewServeMux()
	mux.Handle("/metrics", e)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := &http.Server{Addr: env("LISTEN_ADDR", ":9101"), Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	slog.Info("serving", "addr", srv.Addr, "repo", e.gh.Repo, "workflow", e.gh.Workflow)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("server", "err", err)
		os.Exit(1)
	}
}

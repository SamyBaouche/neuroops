package ai

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestLoad measures a model server with more and more incidents at once
// (make gpu-bench). It only runs when NEUROOPS_LOAD is set.
func TestLoad(t *testing.T) {
	if os.Getenv("NEUROOPS_LOAD") == "" {
		t.Skip("set NEUROOPS_LOAD=1 (make gpu-bench)")
	}
	advisor, err := FromEnv()
	if err != nil || advisor == nil {
		t.Fatalf("NEUROOPS_AI_* variables: %v", err)
	}
	usdPerHour, _ := strconv.ParseFloat(os.Getenv("NEUROOPS_GPU_USD_PER_HOUR"), 64)
	cases := loadCases(t)
	names := make([]string, 0, len(cases))
	for n := range cases {
		names = append(names, n)
	}
	slices.Sort(names)

	var b strings.Builder
	b.WriteString("| At once | Diagnoses | Failed | p50 | p95 | Diagnoses per minute | Output tokens/s | USD per 1,000 |\n" +
		"| --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, workers := range []int{1, 4, 8, 16} {
		jobs := make(chan Incident)
		var mu sync.Mutex
		var took []time.Duration
		failed, tokens := 0, 0
		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				for in := range jobs {
					start := time.Now()
					adv, err := advisor.Advise(context.Background(), in)
					mu.Lock()
					if err != nil {
						failed++
						t.Log(err)
					} else {
						took, tokens = append(took, time.Since(start)), tokens+adv.Usage.OutputTokens
					}
					mu.Unlock()
				}
			})
		}
		start := time.Now()
		for i := range max(20, workers*6) {
			in := cases[names[i%len(names)]].Incident
			// First field of the prompt: the server cannot reuse the previous answer to the same incident.
			in.Namespace = fmt.Sprintf("shop-%d-%d", workers, i)
			jobs <- in
		}
		close(jobs)
		wg.Wait()
		elapsed := time.Since(start)
		if len(took) == 0 {
			t.Fatalf("no answer with %d at once", workers)
		}
		slices.Sort(took)
		perSecond := float64(len(took)) / elapsed.Seconds()
		fmt.Fprintf(&b, "| %d | %d | %d | %.1f s | %.1f s | %.0f | %.0f | %.3f |\n", workers, len(took), failed,
			percentile(took, 50).Seconds(), percentile(took, 95).Seconds(), perSecond*60,
			float64(tokens)/elapsed.Seconds(), usdPerHour/3600/perSecond*1000)
	}
	t.Logf("\n%s", b.String())
	if out := os.Getenv("NEUROOPS_LOAD_REPORT"); out != "" {
		if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// percentile is the nearest-rank percentile of sorted durations.
func percentile(sorted []time.Duration, p int) time.Duration {
	return sorted[max((len(sorted)*p+99)/100-1, 0)]
}

func TestPercentile(t *testing.T) {
	var d []time.Duration
	for i := range 20 {
		d = append(d, time.Duration(i+1))
	}
	if percentile(d, 50) != 10 || percentile(d, 95) != 19 || percentile(d[:1], 95) != 1 {
		t.Errorf("p50 = %d, p95 = %d", percentile(d, 50), percentile(d, 95))
	}
}

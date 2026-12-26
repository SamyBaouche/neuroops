package cli

import (
	"strings"
	"testing"
	"time"
)

func TestReportCard(t *testing.T) {
	th := Theme{Color: true}
	segments := []segment{
		{"Kubernetes waits", 45 * time.Second, th.dim},
		{"NeuroOps", time.Second, th.accent},
		{"fix", 200 * time.Millisecond, th.green},
	}
	rows := [][2]string{{"Cause found", strings.Repeat("a long cause ", 12)}}
	card := reportCard(th, "Recovered in 47 s", rows, segments, 80)
	for line := range strings.Lines(card) {
		if n := width(strings.TrimSuffix(line, "\n")); n != 80 {
			t.Errorf("%d columns: %q", n, plain(line))
		}
	}
	for _, want := range []string{"Recovered in 47 s", "Cause found", "Kubernetes waits 45 s", "NeuroOps 1 s", "fix under 1 s"} {
		if !strings.Contains(plain(card), want) {
			t.Errorf("missing %q in\n%s", want, plain(card))
		}
	}
	bar := timeline(segments, 40)[0]
	if width(bar) != 40 || !strings.Contains(bar, th.accent("━━")) {
		t.Errorf("a short part must stay visible: %q", bar)
	}
	if timeline(nil, 40) != nil {
		t.Error("no timeline without durations")
	}
}

package cli

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var at = time.Date(2026, 12, 25, 2, 0, 0, 0, time.UTC)

func demoSnapshot() Snapshot {
	inc := func(id, ns, name, rem, status, summary string, ago time.Duration, advice ...string) Incident {
		seen := at.Add(-ago)
		return Incident{ID: id, Namespace: ns, Workload: "Deployment/" + name, Remediator: rem, Status: status,
			Summary: summary, Policy: "default", Mode: "pr", Count: 1, FirstSeen: seen, LastSeen: seen, Advice: advice,
			Timeline: []Entry{{Time: seen, Status: status, Message: summary}}}
	}
	probe := inc("3f2a91c", "neuroops-staging", "shop-api", "rollout", statusPROpened,
		"Opened https://github.com/o/r/pull/42: AI-proposed fix for shop-api: set readinessProbe.httpGet.path to /ready",
		12*time.Second, "Cause (90% confident): The readiness probe path was changed from /ready to /healthz/ready, "+
			"which does not exist and returns a 404.", "Set readinessProbe.httpGet.path back to /ready.",
		"Merge the pull request, then check that the rollout completes.")
	probe.PullRequest = "https://github.com/o/r/pull/42"
	return Snapshot{At: at, Incidents: []Incident{
		probe,
		inc("91bd04e", "shop", "worker", "oomkill", statusRefused,
			"guardrail: 6Gi is above maxMemory 4Gi", 4*time.Minute),
		inc("c07e55a", "shop", "checkout", "imagepull", statusReported,
			"Fix image tag of checkout from v1.8.O to v1.8.0 (likely typo)", 26*time.Minute),
		inc("a4410f2", "payments", "ledger", "containerconfig", statusDiagnosed,
			"ledger: container api cannot start: secret \"ledger-db\" not found", 3*time.Hour,
			"Cause (100% confident): The Secret ledger-db does not exist.", "Create it from Secrets Manager."),
	}, Policies: []Policy{
		{Name: "default", Mode: "pr", Namespaces: "neuroops.io/enabled=true", LastResult: statusPROpened,
			LastWorkload: "neuroops-staging/Deployment/shop-api", LastTime: at.Add(-12 * time.Second)},
		{Name: "sandbox", Mode: "dry-run", Namespaces: "team=sandbox"},
	}}
}

func newScreen(color bool) *Screen {
	s := &Screen{Theme: Theme{Color: color}, Cluster: "neuroops-demo", Scope: "all namespaces"}
	s.Update(demoSnapshot())
	return s
}

func text(s *Screen, cols, rows int) string { return strings.Join(s.View(cols, rows, at), "\n") }

func TestViewFillsTheTerminalExactly(t *testing.T) {
	for _, color := range []bool{true, false} {
		for _, size := range [][2]int{{60, 16}, {80, 24}, {109, 30}, {110, 30}, {160, 45}, {300, 80}, {20, 5}} {
			s := newScreen(color)
			for _, tab := range []rune{'1', '2'} {
				s.Handle(Press{KeyText, tab})
				lines := s.View(size[0], size[1], at)
				if len(lines) != size[1] {
					t.Fatalf("%v: %d lines", size, len(lines))
				}
				for i, l := range lines {
					if width(l) != size[0] {
						t.Fatalf("%v color=%v tab=%c line %d has %d columns: %q", size, color, tab, i, width(l), plain(l))
					}
				}
			}
		}
	}
}

func TestMoveFollowsTheIncident(t *testing.T) {
	s := newScreen(false)
	s.Handle(Press{Key: KeyDown})
	if !strings.Contains(text(s, 140, 40), "Incident 91bd04e") {
		t.Fatal("down should select the second incident")
	}
	// A new incident arrives on top: the selection must not jump.
	data := demoSnapshot()
	data.Incidents = append([]Incident{{ID: "new0000", Workload: "Deployment/new", Status: statusReported}}, data.Incidents...)
	s.Update(data)
	if !strings.Contains(text(s, 140, 40), "Incident 91bd04e") {
		t.Error("the selection moved to another incident")
	}
	for range 10 {
		s.Handle(Press{KeyText, 'k'})
	}
	if !strings.Contains(text(s, 140, 40), "Incident new0000") {
		t.Error("up should stop on the first incident")
	}
}

func TestFilter(t *testing.T) {
	s := newScreen(false)
	for _, p := range ParseKeys([]byte("/quit")) { // letters are text here, not commands
		if _, quit := s.Handle(p); quit {
			t.Fatal("typing q in the filter must not quit")
		}
	}
	if out := text(s, 140, 40); !strings.Contains(out, "Nothing matches /quit") {
		t.Errorf("empty filter result:\n%s", out)
	}
	s.Handle(Press{Key: KeyEscape})
	for _, p := range ParseKeys([]byte("/LEDGR\x7fER\r")) {
		s.Handle(p)
	}
	if out := text(s, 140, 40); !strings.Contains(out, "Incidents 1/1") || !strings.Contains(out, "Incident a4410f2") {
		t.Errorf("filter:\n%s", out)
	}
	s.Handle(Press{Key: KeyEscape})
	if !strings.Contains(text(s, 140, 40), "Incidents 1/4") {
		t.Error("escape should clear the filter")
	}
}

func TestOpenAndQuit(t *testing.T) {
	s := newScreen(false)
	if url, _ := s.Handle(Press{KeyText, 'o'}); url != "https://github.com/o/r/pull/42" {
		t.Errorf("open = %q", url)
	}
	s.Handle(Press{Key: KeyDown})
	if url, _ := s.Handle(Press{Key: KeyEnter}); url != "" {
		t.Errorf("no pull request to open, got %q", url)
	}
	for _, p := range []Press{{KeyText, 'q'}, {Key: KeyQuit}} {
		if _, quit := s.Handle(p); !quit {
			t.Errorf("%v should quit", p)
		}
	}
}

func TestErrorsKeepTheLastData(t *testing.T) {
	s := newScreen(false)
	s.Update(Snapshot{Err: errors.New("connection refused")})
	out := text(s, 140, 40)
	if !strings.Contains(out, "connection refused") || !strings.Contains(out, "shop-api") {
		t.Errorf("view:\n%s", out)
	}
	s.Update(demoSnapshot())
	if !strings.Contains(text(s, 140, 40), "live") {
		t.Error("the error should disappear after a good read")
	}
}

func TestScrollStopsAtTheEnd(t *testing.T) {
	s := newScreen(false)
	for range 50 {
		s.Handle(Press{Key: KeyPageDown})
	}
	if out := text(s, 80, 20); !strings.Contains(out, "Details") || strings.Contains(out, "more (PgDn)") {
		t.Errorf("view:\n%s", out)
	}
	s.Handle(Press{Key: KeyPageUp})
	if s.scroll < 0 {
		t.Errorf("scroll = %d", s.scroll)
	}
}

func TestParseKeys(t *testing.T) {
	got := ParseKeys([]byte("\033[A\033OB\033[6~é\t\x03"))
	want := []Press{{Key: KeyUp}, {Key: KeyDown}, {Key: KeyPageDown}, {KeyText, 'é'}, {Key: KeyTab}, {Key: KeyQuit}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("press %d = %v, want %v", i, got[i], want[i])
		}
	}
	if k := ParseKeys([]byte("\033")); len(k) != 1 || k[0].Key != KeyEscape {
		t.Errorf("escape alone = %v", k)
	}
	if k := ParseKeys([]byte("\033[1;5C")); len(k) != 0 {
		t.Errorf("unknown sequence = %v", k)
	}
}

func TestTextHelpers(t *testing.T) {
	th := Theme{Color: true}
	if got := pad(th.red("abcdef"), 4); plain(got) != "abc…" || !strings.Contains(got, "\033[0m") {
		t.Errorf("pad = %q", got)
	}
	for _, l := range wrap("a https://example.com/a/very/long/path end", 12) {
		if width(l) > 12 {
			t.Errorf("line too long: %q", l)
		}
	}
	if strings.Contains((Theme{}).status(statusRefused), "\033") {
		t.Error("the plain theme must not print colors")
	}
}

func TestHome(t *testing.T) {
	commands := []Command{
		{"See what happened", "tui", "Full-screen live view: incidents, AI diagnosis, pull requests, policies"},
		{"Set up", "doctor", "Check that NeuroOps is installed and ready"},
	}
	for _, cols := range []int{40, 80, 200} {
		var b strings.Builder
		if err := Home(&b, Theme{Color: true}, "v1", commands, cols); err != nil {
			t.Fatal(err)
		}
		out := plain(b.String())
		for _, want := range []string{"tui", "doctor", "Set up", "--context"} {
			if !strings.Contains(out, want) {
				t.Errorf("%d columns: lacks %q:\n%s", cols, want, out)
			}
		}
		if hasLogo := strings.Contains(out, "██"); hasLogo != (cols >= 80) {
			t.Errorf("%d columns: logo = %v", cols, hasLogo)
		}
	}
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SamyBaouche/neuroops/internal/cli"
)

func run(t *testing.T, args ...string) string {
	t.Helper()
	root := newRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestHomeListsEveryCommand(t *testing.T) {
	home := run(t)
	for _, name := range []string{"tui", "incidents", "explain", "policies", "demo", "doctor", "completion"} {
		if !strings.Contains(home, "    "+name) {
			t.Errorf("home lacks %q:\n%s", name, home)
		}
	}
	if run(t, "--help") != home {
		t.Error("--help should show the home screen")
	}
	if help := run(t, "demo", "--help"); !strings.Contains(help, "--keep") || strings.Contains(help, "██") {
		t.Errorf("the help of a command should list its flags:\n%s", help)
	}
}

func TestIncidentsSinceRejectsBadDurations(t *testing.T) {
	for _, test := range []struct{ age, want string }{
		{"yesterday", "invalid"},
		{"-1m", "positive"},
		{"0", "positive"},
	} {
		t.Run(test.age, func(t *testing.T) {
			root := newRoot()
			root.SetArgs([]string{"incidents", "--since", test.age})
			err := root.Execute()
			if err == nil || !strings.Contains(err.Error(), "--since") || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("incidents --since %s: want a duration error, got %v", test.age, err)
			}
		})
	}
}

func TestIncidentsSinceFiltersTableAndJSON(t *testing.T) {
	now := time.Now()
	items := []cli.Incident{
		{Workload: "Deployment/recurred", FirstSeen: now.Add(-2 * time.Hour), LastSeen: now.Add(-time.Minute)},
		{Workload: "Deployment/stale", FirstSeen: now.Add(-time.Hour), LastSeen: now.Add(-time.Hour)},
	}
	for _, format := range []string{cli.FormatTable, cli.FormatJSON} {
		t.Run(format, func(t *testing.T) {
			var out bytes.Buffer
			cmd := incidentsCmd(&options{output: format, noColor: true}, func(context.Context) ([]cli.Incident, error) {
				return items, nil
			})
			cmd.SetOut(&out)
			cmd.SetArgs([]string{"--since", "30m"})
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			if format == cli.FormatJSON {
				var got []cli.Incident
				if err := json.Unmarshal(out.Bytes(), &got); err != nil || len(got) != 1 || got[0].Workload != items[0].Workload {
					t.Fatalf("unexpected JSON: %s (err: %v)", out.String(), err)
				}
			} else if !strings.Contains(out.String(), items[0].Workload) || strings.Contains(out.String(), items[1].Workload) {
				t.Fatalf("unexpected table: %s", out.String())
			}
		})
	}
}

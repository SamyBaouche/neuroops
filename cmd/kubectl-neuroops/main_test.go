package main

import (
	"bytes"
	"strings"
	"testing"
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

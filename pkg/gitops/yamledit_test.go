package gitops_test

import (
	"strings"
	"testing"

	"github.com/SamyBaouche/neuroops/pkg/gitops"
)

const values = `# Demo app values
replicaCount: 2
resources:
  requests:
    memory: 64Mi
  limits:
    cpu: 500m
    memory: 128Mi # hit by /oom
env:
  - name: A
    value: "1"
`

func TestSetValueInPlaceKeepsTheRestOfTheFile(t *testing.T) {
	out, old, err := gitops.SetValue([]byte(values), "resources.limits.memory", "192Mi")
	if err != nil {
		t.Fatal(err)
	}
	if old != "128Mi" {
		t.Errorf("old = %q, want 128Mi", old)
	}
	want := strings.Replace(values, "memory: 128Mi # hit by /oom", "memory: 192Mi # hit by /oom", 1)
	if string(out) != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestSetValueKeepsQuotes(t *testing.T) {
	out, _, err := gitops.SetValue([]byte("a:\n  b: \"1Gi\"\n"), "a.b", "2Gi")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "a:\n  b: \"2Gi\"\n" {
		t.Errorf("got %q", out)
	}
}

func TestSetValueAddsMissingKeys(t *testing.T) {
	out, old, err := gitops.SetValue([]byte("replicaCount: 1\n"), "resources.limits.memory", "192Mi")
	if err != nil {
		t.Fatal(err)
	}
	if old != "" {
		t.Errorf("old = %q, want empty", old)
	}
	for _, want := range []string{"replicaCount: 1", "resources:", "limits:", "memory: 192Mi"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("output misses %q:\n%s", want, out)
		}
	}
}

func TestSetValueRejectsNonScalar(t *testing.T) {
	if _, _, err := gitops.SetValue([]byte(values), "resources.limits", "1"); err == nil {
		t.Fatal("want an error when the key is a mapping")
	}
}

package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type evalCase struct {
	ExpectCategories []string `json:"expectCategories"`
	ExpectChange     string   `json:"expectChange"`
	// MaxConfidence, when set, checks that the model admits what it cannot know.
	MaxConfidence float64 `json:"maxConfidence,omitempty"`
	Incident         Incident `json:"incident"`
}

func loadCases(t *testing.T) map[string]evalCase {
	t.Helper()
	files, err := filepath.Glob("testdata/incidents/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no recorded incidents: %v", err)
	}
	cases := map[string]evalCase{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var c evalCase
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		cases[strings.TrimSuffix(filepath.Base(f), ".json")] = c
	}
	return cases
}

func TestRecordedIncidentsAreValid(t *testing.T) {
	for name, c := range loadCases(t) {
		for _, cat := range c.ExpectCategories {
			if !slices.Contains(Categories, cat) {
				t.Errorf("%s expects unknown category %q", name, cat)
			}
		}
		if c.ExpectChange != "" && c.Incident.Editable[c.ExpectChange] == "" {
			t.Errorf("%s expects a change to %q, which is not editable", name, c.ExpectChange)
		}
	}
}

// TestEval sends every recorded incident to a real model (make eval). It costs
// about 0.02 USD on Nova 2 Lite, so it only runs when NEUROOPS_EVAL is set.
func TestEval(t *testing.T) {
	if os.Getenv("NEUROOPS_EVAL") == "" {
		t.Skip("set NEUROOPS_EVAL=1 (make eval)")
	}
	advisor, err := FromEnv()
	if err != nil || advisor == nil {
		t.Fatalf("NEUROOPS_AI_* variables: %v", err)
	}
	var b strings.Builder
	b.WriteString("| Incident | Expected | Answer | Confidence | Fix proposed | Cost (USD) | Result |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n")
	cases := loadCases(t)
	names := make([]string, 0, len(cases))
	for n := range cases {
		names = append(names, n)
	}
	slices.Sort(names)
	passed, total := 0, 0.0
	for _, name := range names {
		c := cases[name]
		expected := strings.Join(c.ExpectCategories, " or ")
		adv, err := advisor.Advise(context.Background(), c.Incident)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			fmt.Fprintf(&b, "| %s | %s | error | | | | FAIL |\n", name, expected)
			continue
		}
		var keys []string
		for _, ch := range adv.Changes {
			keys = append(keys, fmt.Sprintf("`%s` %s -> %s", ch.Key, ch.From, ch.To))
		}
		ok := slices.Contains(c.ExpectCategories, adv.Category)
		if c.ExpectChange != "" {
			ok = ok && slices.ContainsFunc(adv.Changes, func(ch Change) bool { return ch.Key == c.ExpectChange })
		}
		if c.MaxConfidence > 0 {
			ok = ok && adv.Confidence <= c.MaxConfidence && len(adv.Changes) == 0
		}
		result := "FAIL"
		if ok {
			result, passed = "pass", passed+1
		} else {
			t.Errorf("%s: got %s at %.2f (%s), want %s", name, adv.Category, adv.Confidence, adv.RootCause, expected)
		}
		total += adv.CostUSD
		t.Logf("%s: %s\n  steps: %s", name, adv.RootCause, strings.Join(adv.Steps, " | "))
		fmt.Fprintf(&b, "| %s | %s | %s | %.2f | %s | %.4f | %s |\n", name, expected, adv.Category, adv.Confidence,
			strings.Join(keys, "; "), adv.CostUSD, result)
	}
	fmt.Fprintf(&b, "\n%d/%d correct, %.4f USD in total. Model: `%s`.\n", passed, len(cases), total,
		os.Getenv("NEUROOPS_AI_MODEL"))
	t.Logf("\n%s", b.String())
	if out := os.Getenv("NEUROOPS_EVAL_REPORT"); out != "" {
		header := "# AI evaluation\n\nRecorded incidents in `pkg/ai/testdata/incidents`, " +
			"sent to the real model with `make eval`.\n\n"
		if err := os.WriteFile(out, []byte(header+b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

package controller

import (
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
)

func TestProtectedNamespace(t *testing.T) {
	for ns, want := range map[string]bool{
		"kube-system":     true,
		"kube-public":     true,
		"kube-node-lease": true,
		"neuroops-system": true,
		"default":         false,
		"shop":            false,
	} {
		if got := protectedNamespace(ns, "neuroops-system"); got != want {
			t.Errorf("protectedNamespace(%q) = %v, want %v", ns, got, want)
		}
	}
	if protectedNamespace("neuroops-system", "") {
		t.Error("an unknown operator namespace must not protect everything named like it")
	}
}

func TestExcludedByPolicy(t *testing.T) {
	spec := &remediationv1alpha1.RemediationPolicySpec{
		Guardrails: &remediationv1alpha1.GuardrailsSpec{ExcludedNamespaces: []string{"payments"}},
	}
	if !excludedByPolicy(spec, "payments") || excludedByPolicy(spec, "shop") {
		t.Error("excludedNamespaces not applied")
	}
	if excludedByPolicy(&remediationv1alpha1.RemediationPolicySpec{}, "payments") {
		t.Error("no guardrails must exclude nothing")
	}
}

func TestEffectiveMode(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec remediationv1alpha1.RemediationPolicySpec
		want remediationv1alpha1.Mode
	}{
		{"empty is dry-run", remediationv1alpha1.RemediationPolicySpec{}, remediationv1alpha1.ModeDryRun},
		{"pr stays pr", remediationv1alpha1.RemediationPolicySpec{Mode: remediationv1alpha1.ModePR},
			remediationv1alpha1.ModePR},
		{"auto without allowAuto falls back to dry-run",
			remediationv1alpha1.RemediationPolicySpec{Mode: remediationv1alpha1.ModeAuto},
			remediationv1alpha1.ModeDryRun},
		{"auto with allowAuto", remediationv1alpha1.RemediationPolicySpec{Mode: remediationv1alpha1.ModeAuto,
			Guardrails: &remediationv1alpha1.GuardrailsSpec{AllowAuto: true}}, remediationv1alpha1.ModeAuto},
	} {
		if got := effectiveMode(&tc.spec); got != tc.want {
			t.Errorf("%s: effectiveMode = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestEnforceCaps(t *testing.T) {
	plan := func(changes ...remediator.Change) *remediator.Plan {
		return &remediator.Plan{Finding: &remediator.Finding{}, Summary: "fix", Changes: changes}
	}
	maxMem := resource.MustParse("1Gi")
	spec := &remediationv1alpha1.RemediationPolicySpec{Guardrails: &remediationv1alpha1.GuardrailsSpec{
		MaxMemory: &maxMem, MaxReplicas: new(int32(5)),
	}}

	for _, tc := range []struct {
		name        string
		plan        *remediator.Plan
		spec        *remediationv1alpha1.RemediationPolicySpec
		wantRefused string
	}{
		{"memory under the cap", plan(remediator.Change{Path: "containers[a].resources.limits.memory", To: "768Mi"}),
			spec, ""},
		{"memory at the cap", plan(remediator.Change{Path: "resources.limits.memory", To: "1Gi"}), spec, ""},
		{"memory above the cap", plan(remediator.Change{Path: "resources.requests.memory", To: "2Gi"}),
			spec, "above maxMemory 1Gi"},
		{"bad quantity", plan(remediator.Change{Path: "resources.limits.memory", To: "lots"}),
			spec, "not a valid quantity"},
		{"replicas above the cap", plan(remediator.Change{Path: "replicas", To: "8"}),
			spec, "above maxReplicas 5"},
		{"default memory cap is 4Gi", plan(remediator.Change{Path: "resources.limits.memory", To: "6Gi"}),
			&remediationv1alpha1.RemediationPolicySpec{}, "above maxMemory 4Gi"},
		{"default replica cap is 10", plan(remediator.Change{Path: "autoscaling.replicas", To: "12"}),
			&remediationv1alpha1.RemediationPolicySpec{}, "above maxReplicas 10"},
		{"other fields are not capped", plan(remediator.Change{Path: "image.tag", To: "v1"}), spec, ""},
	} {
		got := enforceCaps(tc.plan, tc.spec)
		if tc.wantRefused == "" {
			if got.Refused {
				t.Errorf("%s: refused (%s), want allowed", tc.name, got.RefusedReason)
			}
			continue
		}
		if !got.Refused || !strings.Contains(got.RefusedReason, tc.wantRefused) ||
			!strings.HasPrefix(got.RefusedReason, "guardrail: ") || len(got.Changes) != 0 {
			t.Errorf("%s: got %+v, want a refusal containing %q", tc.name, got, tc.wantRefused)
		}
	}

	refused := &remediator.Plan{Refused: true, RefusedReason: "disabled"}
	if enforceCaps(refused, spec) != refused {
		t.Error("an already refused plan must pass through unchanged")
	}
}

func TestRateLimiter(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	l := newRateLimiter(time.Hour)
	l.now = func() time.Time { return now }

	for i := range 3 {
		if !l.allow("shop", 3) {
			t.Fatalf("event %d should be allowed", i+1)
		}
	}
	if l.allow("shop", 3) {
		t.Fatal("the 4th event within the hour must be refused")
	}
	if !l.allow("payments", 3) {
		t.Fatal("another namespace has its own budget")
	}

	now = now.Add(61 * time.Minute)
	if !l.allow("shop", 3) {
		t.Fatal("events older than the window must be forgotten")
	}
}

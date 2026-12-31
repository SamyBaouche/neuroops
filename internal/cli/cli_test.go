package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
)

var now = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func event(name, ns, workload, reason, msg string, ago time.Duration) corev1.Event {
	t := metav1.NewTime(now.Add(-ago))
	return corev1.Event{
		ObjectMeta:     metav1.ObjectMeta{Name: name, Namespace: ns},
		InvolvedObject: corev1.ObjectReference{Kind: "Deployment", Namespace: ns, Name: workload},
		Reason:         reason, Message: msg, Count: 1, FirstTimestamp: t, LastTimestamp: t,
	}
}

func sampleEvents() []corev1.Event {
	return []corev1.Event{
		event("e1", "staging", "api", "NeuroOpsRemediationPlanned",
			"[oomkill] container api OOMKilled: raise memory limit 64Mi -> 96Mi (policy default, mode pr)", 10*time.Minute),
		event("e2", "staging", "api", "NeuroOpsPullRequestOpened",
			"[oomkill] opened https://github.com/o/r/pull/42 (policy default, mode pr)", 2*time.Minute),
		event("e3", "staging", "web", "NeuroOpsDiagnosis",
			"[imagepull] image web:v9 not found in registry (policy default, mode pr)", 30*time.Second),
		event("e4", "staging", "api", "BackOff", "Back-off restarting failed container", time.Minute),
	}
}

func TestFromEvents(t *testing.T) {
	incidents := FromEvents(sampleEvents())
	if len(incidents) != 2 {
		t.Fatalf("got %d incidents, want 2 (BackOff ignored): %+v", len(incidents), incidents)
	}
	web, api := incidents[0], incidents[1]
	if web.Workload != "Deployment/web" || web.Status != "diagnosed" || web.Remediator != "imagepull" {
		t.Errorf("most recent incident = %+v", web)
	}
	if api.Status != "pr-opened" || api.PullRequest != "https://github.com/o/r/pull/42" || api.Count != 2 {
		t.Errorf("api incident = %+v", api)
	}
	if api.Policy != "default" || api.Mode != "pr" || len(api.Timeline) != 2 {
		t.Errorf("policy/mode/timeline = %q %q %d", api.Policy, api.Mode, len(api.Timeline))
	}
	if !api.FirstSeen.Equal(now.Add(-10 * time.Minute)) {
		t.Errorf("first seen = %v", api.FirstSeen)
	}
	if again := FromEvents(sampleEvents()); again[1].ID != api.ID {
		t.Error("incident IDs must be stable")
	}
}

func TestFromEventsUnparsedMessage(t *testing.T) {
	inc := FromEvents([]corev1.Event{event("x", "ns", "w", "NeuroOpsRemediationRefused", "free text", 0)})
	if len(inc) != 1 || inc[0].Remediator != "unknown" || inc[0].Summary != "free text" {
		t.Errorf("got %+v", inc)
	}
}

func TestIncidentsSinceUsesLastSeen(t *testing.T) {
	all := FromEvents(sampleEvents())
	// The api incident started ten minutes ago, but recurred at the cutoff.
	got := IncidentsSince(all, now.Add(-2*time.Minute))
	if len(got) != 2 || got[1].Workload != "Deployment/api" || len(got[1].Timeline) != 2 {
		t.Fatalf("incident recurring at the cutoff lost its history: %+v", got)
	}
	got = IncidentsSince(all, now.Add(-time.Minute))
	if len(got) != 1 || got[0].Workload != "Deployment/web" {
		t.Fatalf("last minute: %+v", got)
	}
	if got := IncidentsSince(all, now); len(got) != 0 || got == nil {
		t.Fatalf("no matches should produce an empty list, got %#v", got)
	}
}

func TestFind(t *testing.T) {
	incidents := FromEvents(sampleEvents())
	for _, ref := range []string{incidents[1].ID[:4], "api", "Deployment/api"} {
		if got, err := Find(incidents, ref); err != nil || got.Workload != "Deployment/api" {
			t.Errorf("Find(%q) = %v, %v", ref, got.Workload, err)
		}
	}
	if _, err := Find(incidents, "nope"); err == nil {
		t.Error("want an error for an unknown incident")
	}
	if _, err := Find(incidents, ""); err == nil || !strings.Contains(err.Error(), "matches 2") {
		t.Errorf("empty ref should be ambiguous, got %v", err)
	}
}

func TestWriteIncidents(t *testing.T) {
	var b bytes.Buffer
	if err := WriteIncidents(&b, Theme{}, FromEvents(sampleEvents()), FormatTable, now); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	wants := []string{"ID", "PULL REQUEST", "Deployment/api", "pr-opened", "2m", "https://github.com/o/r/pull/42"}
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("table lacks %q:\n%s", want, out)
		}
	}

	b.Reset()
	if err := WriteIncidents(&b, Theme{}, FromEvents(sampleEvents()), FormatJSON, now); err != nil {
		t.Fatal(err)
	}
	var decoded []Incident
	if err := json.Unmarshal(b.Bytes(), &decoded); err != nil || len(decoded) != 2 {
		t.Errorf("json output: %v, %d items", err, len(decoded))
	}

	b.Reset()
	_ = WriteIncidents(&b, Theme{}, nil, FormatTable, now)
	if !strings.Contains(b.String(), "No incidents") {
		t.Errorf("empty output = %q", b.String())
	}
}

func TestExplain(t *testing.T) {
	inc := FromEvents(sampleEvents())[1]
	var b bytes.Buffer
	if err := Explain(&b, Theme{}, inc, FormatTable, now); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"Incident " + inc.ID, "oomkill", "raise memory limit", "Review and merge", "Timeline"} {
		if !strings.Contains(out, want) {
			t.Errorf("explain lacks %q:\n%s", want, out)
		}
	}
}

func TestAge(t *testing.T) {
	cases := map[time.Duration]string{
		30 * time.Second: "30s", 5 * time.Minute: "5m", 3 * time.Hour: "3h", 72 * time.Hour: "3d",
	}
	for d, want := range cases {
		if got := Age(now, now.Add(-d)); got != want {
			t.Errorf("Age(%v) = %q, want %q", d, got, want)
		}
	}
	if Age(now, time.Time{}) != "-" {
		t.Error("zero time should print -")
	}
}

func TestLoadWithFakeClient(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = remediationv1alpha1.AddToScheme(scheme)
	events := sampleEvents()
	policy := &remediationv1alpha1.RemediationPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "default"},
		Spec: remediationv1alpha1.RemediationPolicySpec{
			Mode:              remediationv1alpha1.ModeDryRun,
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"neuroops.io/enabled": "true"}},
		},
		Status: remediationv1alpha1.RemediationPolicyStatus{LastRemediation: &remediationv1alpha1.LastRemediation{
			Time: metav1.NewTime(now.Add(-time.Minute)), Remediator: "oomkill",
			Workload: "staging/Deployment/api", Result: "reported",
		}},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(&events[0], &events[1], &events[2], &events[3], policy).Build()

	incidents, err := LoadIncidents(context.Background(), c, "staging")
	if err != nil || len(incidents) != 2 {
		t.Fatalf("LoadIncidents = %d, %v", len(incidents), err)
	}
	policies, err := LoadPolicies(context.Background(), c)
	if err != nil || len(policies) != 1 {
		t.Fatalf("LoadPolicies = %d, %v", len(policies), err)
	}
	if p := policies[0]; p.Mode != "dry-run" || p.Namespaces != "neuroops.io/enabled=true" || p.LastResult != "reported" {
		t.Errorf("policy = %+v", p)
	}
	snap := Load(context.Background(), c, "")
	if snap.Err != nil || len(snap.Incidents) != 2 || len(snap.Policies) != 1 {
		t.Errorf("snapshot = %+v", snap)
	}
}

func TestAdviceIsShownButIsNotAStatus(t *testing.T) {
	events := append(sampleEvents(), event("e5", "staging", "web", "NeuroOpsAdvice",
		"[imagepull] Cause (90% confident): the tag has a typo || Fix the tag in Git || Merge (policy default, mode pr)", 0))
	web := FromEvents(events)[0]
	if web.Workload != "Deployment/web" || web.Status != "diagnosed" || web.Count != 1 || len(web.Advice) != 3 {
		t.Fatalf("incident = %+v", web)
	}
	var b bytes.Buffer
	if err := Explain(&b, Theme{}, web, FormatTable, now); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"AI diagnosis", "90% confident", "the tag has a typo", "2. Merge"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("explain lacks %q:\n%s", want, b.String())
		}
	}
}

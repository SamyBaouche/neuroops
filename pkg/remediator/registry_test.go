package remediator_test

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
	"github.com/SamyBaouche/neuroops/pkg/remediator/remediatortest"
)

// fakeRemediator flags pods labelled broken=true and proposes a label change,
// refusing when the policy is in auto mode. It only exists to test the
// registry and the harness.
type fakeRemediator struct{ name string }

func (f fakeRemediator) Name() string { return f.name }

func (f fakeRemediator) Detect(_ context.Context, obj client.Object) (*remediator.Finding, error) {
	pod, ok := obj.(*corev1.Pod)
	if !ok || pod.Labels["broken"] != "true" {
		return nil, nil
	}
	return &remediator.Finding{
		Remediator: f.name,
		Workload:   remediator.Workload{Namespace: pod.Namespace, Kind: "Pod", Name: pod.Name},
		Reason:     "Broken",
	}, nil
}

func (f fakeRemediator) Plan(
	_ context.Context, fd *remediator.Finding, p *remediationv1alpha1.RemediationPolicySpec,
) (*remediator.Plan, error) {
	if p.Mode == remediationv1alpha1.ModeAuto {
		return &remediator.Plan{Finding: fd, Refused: true, RefusedReason: "fake refuses auto mode"}, nil
	}
	return &remediator.Plan{
		Finding: fd,
		Summary: "fix broken label",
		Changes: []remediator.Change{{Path: "metadata.labels.broken", From: "true", To: "false"}},
	}, nil
}

func pod(labels map[string]string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "demo", Name: "api", Labels: labels}}
}

func TestRegistry(t *testing.T) {
	reg := remediator.NewRegistry()
	reg.MustRegister(fakeRemediator{name: "b"}, fakeRemediator{name: "a"})

	if err := reg.Register(fakeRemediator{name: "a"}); err == nil {
		t.Fatal("duplicate name was accepted")
	}
	if err := reg.Register(fakeRemediator{name: ""}); err == nil {
		t.Fatal("empty name was accepted")
	}
	if _, ok := reg.Get("a"); !ok {
		t.Fatal(`Get("a") not found`)
	}
	all := reg.All()
	if len(all) != 2 || all[0].Name() != "b" || all[1].Name() != "a" {
		t.Fatalf("All() should keep registration order, got %v", all)
	}
}

func TestHarnessWithFake(t *testing.T) {
	remediatortest.Run(t, fakeRemediator{name: "fake"}, []remediatortest.Case{
		{
			Name:        "healthy pod",
			Object:      pod(nil),
			WantFinding: false,
		},
		{
			Name:        "broken pod in dry-run",
			Object:      pod(map[string]string{"broken": "true"}),
			Policy:      remediationv1alpha1.RemediationPolicySpec{Mode: remediationv1alpha1.ModeDryRun},
			WantFinding: true,
			WantReason:  "Broken",
			WantChanges: []remediator.Change{{Path: "metadata.labels.broken", From: "true", To: "false"}},
		},
		{
			Name:        "broken pod in auto is refused",
			Object:      pod(map[string]string{"broken": "true"}),
			Policy:      remediationv1alpha1.RemediationPolicySpec{Mode: remediationv1alpha1.ModeAuto},
			WantFinding: true,
			WantRefused: true,
		},
	})
}

func TestWorkloadString(t *testing.T) {
	w := remediator.Workload{Namespace: "demo", Kind: "Deployment", Name: "api"}
	if got := w.String(); got != "demo/Deployment/api" {
		t.Fatalf("String() = %q", got)
	}
}

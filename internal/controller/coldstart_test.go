package controller

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/ai"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
	"github.com/SamyBaouche/neuroops/pkg/remediators/rollout"
)

func TestColdStarts(t *testing.T) {
	now := time.Unix(0, 0)
	c := newColdStarts()
	c.now = func() time.Time { return now }

	if c.waiting("a") || !c.wait("a", time.Minute) || !c.waiting("a") || c.count() != 1 {
		t.Fatal("the first attempt must wait")
	}
	now = now.Add(40 * time.Second)
	if !c.wait("a", time.Minute) {
		t.Error("still within the limit")
	}
	now = now.Add(30 * time.Second)
	if c.wait("a", time.Minute) || c.count() != 0 {
		t.Error("the limit counts from the first attempt")
	}
	c.wait("gone", time.Hour)
	now = now.Add(coldStartStale + time.Second)
	if c.count() != 0 {
		t.Error("an incident that stopped asking must not keep a GPU on")
	}
	if c.wait("off", 0) {
		t.Error("a limit of zero never waits")
	}
}

// noRule finds a failure that no rule can fix.
type noRule struct{ plan *remediator.Plan }

func (noRule) Name() string { return rollout.Name }

func (n noRule) Detect(context.Context, client.Object) (*remediator.Finding, error) {
	return n.plan.Finding, nil
}

func (n noRule) Plan(
	context.Context, *remediator.Finding, *remediationv1alpha1.RemediationPolicySpec,
) (*remediator.Plan, error) {
	p := *n.plan
	return &p, nil
}

func TestAnIncidentWaitsForTheModel(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := remediationv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	policy := &remediationv1alpha1.RemediationPolicy{ObjectMeta: metav1.ObjectMeta{Name: "default"}}
	advisor := &fakeAdvisor{err: fmt.Errorf("ai backend: %w", ai.ErrModelStarting)}
	rec := record.NewFakeRecorder(10)
	r := &PodWatcher{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(policy).WithStatusSubresource(policy).Build(),
		Scheme: scheme, Recorder: rec, Advisor: advisor, Logs: fakeLogs{}, ModelColdStart: time.Hour,
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "api-2-x"},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{probed(badPath)}},
	}
	rem := noRule{refusedPlan(rollout.Name, "no rule for a probe")}
	handle := func(wantWaiting bool, wantEvents ...string) {
		t.Helper()
		waiting, err := r.handle(context.Background(), policy, pod, rem, rem.plan.Finding)
		if err != nil || waiting != wantWaiting {
			t.Fatalf("waiting = %v, err = %v", waiting, err)
		}
		if len(rec.Events) != len(wantEvents) {
			t.Fatalf("%d events, want %d", len(rec.Events), len(wantEvents))
		}
		for _, want := range wantEvents {
			if e := <-rec.Events; !strings.Contains(e, want) {
				t.Errorf("event %q lacks %q", e, want)
			}
		}
	}

	handle(true, ReasonRemediationRefused) // reported at once, without the AI
	handle(true)                           // asked again, nothing new to say
	if r.WaitingForModel() != 1 {
		t.Error("KEDA must see one waiting incident")
	}
	advisor.err, advisor.advice = nil, probeAdvice(0.9)
	handle(false, ReasonAdvice, ReasonRemediationPlanned) // the model is up
	handle(false)                                         // and the incident is closed
	if r.WaitingForModel() != 0 {
		t.Error("nothing waits any more")
	}
}

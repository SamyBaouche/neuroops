package controller

import (
	"context"
	"errors"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/ai"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
	"github.com/SamyBaouche/neuroops/pkg/remediators/crashloop"
	"github.com/SamyBaouche/neuroops/pkg/remediators/oomkill"
	"github.com/SamyBaouche/neuroops/pkg/remediators/rollout"
)

const (
	badPath  = "/nope"
	goodPath = "/ready"
	probeKey = "readinessProbe.httpGet.path"
	hidden   = "not-for-the-model"
)

type fakeAdvisor struct {
	advice *ai.Advice
	err    error
	got    ai.Incident
}

func (f *fakeAdvisor) Advise(_ context.Context, in ai.Incident) (*ai.Advice, error) {
	f.got = in
	return f.advice, f.err
}

// fakeLogs has no log for the previous container, only for the current one.
type fakeLogs struct{}

func (fakeLogs) Logs(_ context.Context, _, _, _ string, previous bool) (string, error) {
	if previous {
		return "", errors.New("no previous container")
	}
	return "GET /nope 404", nil
}

func probed(path string) corev1.Container {
	return corev1.Container{
		Name: "api", Image: "shop/api:v2",
		Env: []corev1.EnvVar{{Name: "DB_PASSWORD", Value: hidden}, {Name: "LOG_LEVEL", Value: "info"}},
		Resources: corev1.ResourceRequirements{
			Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("64Mi")},
		},
		ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{
			HTTPGet: &corev1.HTTPGetAction{Path: path, Port: intstr.FromInt32(8080)},
		}},
	}
}

func revisionOf(number, path string) *appsv1.ReplicaSet {
	return &appsv1.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "shop", Name: "api-" + number,
			Annotations:     map[string]string{"deployment.kubernetes.io/revision": number},
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: "api", UID: "1"}},
		},
		Spec: appsv1.ReplicaSetSpec{Template: corev1.PodTemplateSpec{
			Spec: corev1.PodSpec{Containers: []corev1.Container{probed(path)}},
		}},
	}
}

func refusedPlan(remediatorName, reason string) *remediator.Plan {
	return &remediator.Plan{
		Finding: &remediator.Finding{
			Remediator: remediatorName, Container: "api", Reason: rollout.ReasonDeadlineExceeded,
			Workload: remediator.Workload{Namespace: "shop", Kind: "Deployment", Name: "api"},
		},
		Refused: true, RefusedReason: reason,
	}
}

func adviceFixture(t *testing.T, advisor Advisor) (*PodWatcher, *record.FakeRecorder, *corev1.Pod) {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(revisionOf("1", goodPath), revisionOf("2", badPath)).Build()
	rec := record.NewFakeRecorder(5)
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "api-2-x"},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{probed(badPath)}},
	}
	return &PodWatcher{Client: c, Scheme: scheme, Recorder: rec, Advisor: advisor, Logs: fakeLogs{}}, rec, pod
}

func probeAdvice(confidence float64) *ai.Advice {
	return &ai.Advice{
		Category: "bad_probe", RootCause: "The probe calls /nope.", Confidence: confidence,
		Steps:   []string{"Set the path to /ready", "Merge the pull request"},
		Changes: []ai.Change{{Key: probeKey, From: badPath, To: goodPath}},
	}
}

func TestAdviceBecomesAPlanWhenNoRuleApplies(t *testing.T) {
	advisor := &fakeAdvisor{advice: probeAdvice(0.9)}
	r, rec, pod := adviceFixture(t, advisor)
	plan := refusedPlan(rollout.Name, "the last change is not an image or resources change")
	policy := &remediationv1alpha1.RemediationPolicy{ObjectMeta: metav1.ObjectMeta{Name: "default"}}

	got, _ := r.advise(context.Background(), policy, pod, plan)

	if got.Refused || got.ReportOnly || !got.AIProposed || len(got.Changes) != 1 {
		t.Fatalf("plan = %+v, want an AI-proposed change", got)
	}
	want := remediator.Change{Path: "containers[api]." + probeKey, From: badPath, To: goodPath}
	if got.Changes[0] != want {
		t.Errorf("change = %+v, want %+v", got.Changes[0], want)
	}
	if !plan.Refused {
		t.Error("the original plan must not be modified")
	}
	event := <-rec.Events
	for _, want := range []string{
		ReasonAdvice, "[rollout] Cause (90% confident)", "|| Set the path", "(policy default, mode dry-run)",
	} {
		if !strings.Contains(event, want) {
			t.Errorf("event lacks %q: %s", want, event)
		}
	}

	in := advisor.got
	if !strings.Contains(in.LastChange, `- `+probeKey+`: "/ready"`) ||
		!strings.Contains(in.LastChange, `+ `+probeKey+`: "/nope"`) {
		t.Errorf("last change = %q", in.LastChange)
	}
	if strings.Contains(in.Spec, hidden) || !strings.Contains(in.Spec, "LOG_LEVEL") {
		t.Errorf("spec leaks a secret or lacks settings: %s", in.Spec)
	}
	if in.Logs != "GET /nope 404" || in.Editable["resources.limits.memory"] != "64Mi" {
		t.Errorf("logs = %q, editable = %v", in.Logs, in.Editable)
	}
	if _, ok := in.Editable["env LOG_LEVEL"]; ok {
		t.Error("environment variables must not be editable")
	}
}

// Seen on EKS: the watcher came from the old, healthy pod. Its probe already has
// the right path, so the AI's fix was dropped as "no change".
func TestAdvisorReadsTheNewestRevision(t *testing.T) {
	podOf := func(name, replicaSet, path string) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: name,
				OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: replicaSet, UID: "2"}}},
			Spec: corev1.PodSpec{Containers: []corev1.Container{probed(path)}},
		}
	}
	old, failing := podOf("api-1-x", "api-1", goodPath), podOf("api-2-x", "api-2", badPath)
	policy := &remediationv1alpha1.RemediationPolicy{}
	for _, exists := range []bool{true, false} { // false: the new pods were refused at admission
		advisor := &fakeAdvisor{advice: probeAdvice(0.9)}
		r, _, _ := adviceFixture(t, advisor)
		if exists {
			if err := r.Create(context.Background(), failing.DeepCopy()); err != nil {
				t.Fatal(err)
			}
		}
		_, _ = r.advise(context.Background(), policy, old, refusedPlan(rollout.Name, "no rule"))
		if got := advisor.got.Editable[probeKey]; got != badPath {
			t.Errorf("new pod exists=%v: the AI sees %s = %q, want the failing value %q", exists, probeKey, got, badPath)
		}
	}
}

func TestApplyAdvice(t *testing.T) {
	spec := &remediationv1alpha1.RemediationPolicySpec{}

	low := applyAdvice(refusedPlan(rollout.Name, "no rule"), probeAdvice(0.4), spec)
	if !low.ReportOnly || low.Refused || len(low.Changes) != 0 || !strings.Contains(low.Summary, badPath) {
		t.Errorf("low confidence must only be a diagnosis: %+v", low)
	}

	rule := refusedPlan(crashloop.Name, "")
	rule.Refused, rule.Summary = false, "roll back"
	rule.Changes = []remediator.Change{{Path: "image.tag", To: "v1"}}
	if got := applyAdvice(rule, probeAdvice(1), spec); got.AIProposed || got.Summary != "roll back" ||
		got.Changes[0].To != "v1" || got.Advice == "" {
		t.Errorf("a rule's fix must win, with the advice added: %+v", got)
	}

	huge := probeAdvice(1)
	huge.Changes = []ai.Change{{Key: "resources.limits.memory", From: "64Mi", To: "64Gi"}}
	if got := applyAdvice(refusedPlan(rollout.Name, "no rule"), huge, spec); !got.Refused ||
		!strings.Contains(got.RefusedReason, "maxMemory") {
		t.Errorf("the guardrails apply to AI changes too: %+v", got)
	}

	for _, p := range []*remediator.Plan{
		refusedPlan(rollout.Name, "guardrail: too much memory"),
		refusedPlan(oomkill.Name, "would exceed the memory cap"),
	} {
		if got := applyAdvice(p, probeAdvice(1), spec); !got.Refused || len(got.Changes) != 0 {
			t.Errorf("the AI must not go around a refusal: %+v", got)
		}
	}
}

func TestAdvisorFailureKeepsThePlan(t *testing.T) {
	policy := &remediationv1alpha1.RemediationPolicy{}
	plan := refusedPlan(rollout.Name, "no rule")
	for _, err := range []error{errors.New("timeout"), ai.ErrBudget} {
		r, rec, pod := adviceFixture(t, &fakeAdvisor{err: err})
		if got, _ := r.advise(context.Background(), policy, pod, plan); got != plan || len(rec.Events) != 0 {
			t.Errorf("%v: plan = %+v, want it unchanged", err, got)
		}
	}
	off, _, pod := adviceFixture(t, nil)
	if got, _ := off.advise(context.Background(), policy, pod, plan); got != plan {
		t.Error("AI off: the plan must be unchanged")
	}
}

func TestAdviceEventFitsInAnEvent(t *testing.T) {
	a := probeAdvice(1)
	a.RootCause = strings.Repeat("é", 2000)
	if n := len(adviceEvent(a)); n > maxAdviceEvent+3 {
		t.Errorf("event is %d bytes", n)
	}
}

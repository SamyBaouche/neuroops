package oomkill_test

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
	"github.com/SamyBaouche/neuroops/pkg/remediator/remediatortest"
	"github.com/SamyBaouche/neuroops/pkg/remediators/oomkill"
)

const hash = "7d9f8c6b5"

type podOpts struct {
	limit      string // "" = no memory limit
	reason     string // last termination reason, "" = none
	ownerKind  string // "" = no owner
	ownerName  string
	restarts   int32
	inCurState bool // put the termination in State instead of LastTerminationState
}

func newPod(o podOpts) *corev1.Pod {
	p := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "demo",
			Name:      "api-" + hash + "-x1y2z",
			Labels:    map[string]string{"pod-template-hash": hash},
		},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "api"}}},
	}
	if o.ownerKind != "" {
		p.OwnerReferences = []metav1.OwnerReference{{Kind: o.ownerKind, Name: o.ownerName}}
	}
	if o.limit != "" {
		p.Spec.Containers[0].Resources.Limits = corev1.ResourceList{
			corev1.ResourceMemory: resource.MustParse(o.limit),
		}
	}
	cs := corev1.ContainerStatus{Name: "api", RestartCount: o.restarts}
	if o.reason != "" {
		term := &corev1.ContainerStateTerminated{Reason: o.reason, ExitCode: 137}
		if o.inCurState {
			cs.State.Terminated = term
		} else {
			cs.LastTerminationState.Terminated = term
		}
	}
	p.Status.ContainerStatuses = []corev1.ContainerStatus{cs}
	return p
}

// oomPod is the common case: a Deployment pod OOMKilled with the given limit.
func oomPod(limit string) *corev1.Pod {
	return newPod(podOpts{
		limit: limit, reason: "OOMKilled", ownerKind: "ReplicaSet", ownerName: "api-" + hash, restarts: 3,
	})
}

func change(from, to string) []remediator.Change {
	return []remediator.Change{{Path: "containers[api].resources.limits.memory", From: from, To: to}}
}

func policy(enabled *bool, percent *int32, maxMemory string) remediationv1alpha1.RemediationPolicySpec {
	o := &remediationv1alpha1.OOMKillSpec{Enabled: enabled, IncreasePercent: percent}
	if maxMemory != "" {
		q := resource.MustParse(maxMemory)
		o.MaxMemory = &q
	}
	return remediationv1alpha1.RemediationPolicySpec{Remediators: &remediationv1alpha1.RemediatorsSpec{OOMKill: o}}
}

func TestOOMKill(t *testing.T) {
	remediatortest.Run(t, oomkill.New(), []remediatortest.Case{
		{
			Name:        "healthy pod",
			Object:      newPod(podOpts{limit: "128Mi", ownerKind: "ReplicaSet", ownerName: "api-" + hash}),
			WantFinding: false,
		},
		{
			Name: "crash that is not an OOM",
			Object: newPod(podOpts{limit: "128Mi", reason: "Error",
				ownerKind: "ReplicaSet", ownerName: "api-" + hash}),
			WantFinding: false,
		},
		{
			Name:        "bare pod without owner is ignored",
			Object:      newPod(podOpts{limit: "128Mi", reason: "OOMKilled"}),
			WantFinding: false,
		},
		{
			Name: "StatefulSet pod is ignored for now",
			Object: newPod(podOpts{limit: "128Mi", reason: "OOMKilled",
				ownerKind: "StatefulSet", ownerName: "db"}),
			WantFinding: false,
		},
		{
			Name:        "defaults: +50%",
			Object:      oomPod("256Mi"),
			WantFinding: true,
			WantReason:  "OOMKilled",
			WantChanges: change("256Mi", "384Mi"),
		},
		{
			Name: "OOM in the current state is detected too",
			Object: newPod(podOpts{limit: "128Mi", reason: "OOMKilled", inCurState: true,
				ownerKind: "ReplicaSet", ownerName: "api-" + hash}),
			WantFinding: true,
			WantChanges: change("128Mi", "192Mi"),
		},
		{
			Name:        "custom increase of 100%",
			Object:      oomPod("256Mi"),
			Policy:      policy(nil, ptr.To(int32(100)), ""),
			WantFinding: true,
			WantChanges: change("256Mi", "512Mi"),
		},
		{
			Name:        "result rounded up to the next MiB",
			Object:      oomPod("100M"), // 100M x 1.5 = 143.05Mi
			WantFinding: true,
			WantChanges: change("100M", "144Mi"),
		},
		{
			Name:        "capped at maxMemory",
			Object:      oomPod("1536Mi"),
			WantFinding: true,
			WantChanges: change("1536Mi", "2Gi"),
		},
		{
			Name:        "custom cap",
			Object:      oomPod("256Mi"),
			Policy:      policy(nil, nil, "300Mi"),
			WantFinding: true,
			WantChanges: change("256Mi", "300Mi"),
		},
		{
			Name:        "refused at the cap",
			Object:      oomPod("2Gi"),
			WantFinding: true,
			WantRefused: true,
		},
		{
			Name:        "refused without a memory limit",
			Object:      oomPod(""),
			WantFinding: true,
			WantRefused: true,
		},
		{
			Name:        "refused when disabled by the policy",
			Object:      oomPod("256Mi"),
			Policy:      policy(ptr.To(false), nil, ""),
			WantFinding: true,
			WantRefused: true,
		},
	})
}

func TestFindingAndExplanation(t *testing.T) {
	ctx := context.Background()
	r := oomkill.New()

	f, err := r.Detect(ctx, oomPod("256Mi"))
	if err != nil || f == nil {
		t.Fatalf("Detect = %v, %v", f, err)
	}
	if got := f.Workload.String(); got != "demo/Deployment/api" {
		t.Errorf("Workload = %q, want demo/Deployment/api", got)
	}
	if f.Container != "api" || f.Evidence["restarts"] != "3" || f.Evidence["exitCode"] != "137" {
		t.Errorf("unexpected finding: %+v", f)
	}

	p, err := r.Plan(ctx, f, &remediationv1alpha1.RemediationPolicySpec{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"OOMKilled", "256Mi", "384Mi", "50%", "To revert"} {
		if !strings.Contains(p.Explanation, want) {
			t.Errorf("explanation misses %q:\n%s", want, p.Explanation)
		}
	}
	if !strings.Contains(p.Summary, "from 256Mi to 384Mi") {
		t.Errorf("summary = %q", p.Summary)
	}
}

func TestRefusalSaysWhy(t *testing.T) {
	ctx := context.Background()
	r := oomkill.New()
	f, _ := r.Detect(ctx, oomPod("2Gi"))
	p, err := r.Plan(ctx, f, &remediationv1alpha1.RemediationPolicySpec{})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Refused || !strings.Contains(p.RefusedReason, "cap") {
		t.Errorf("want a refusal that mentions the cap, got %+v", p)
	}
}

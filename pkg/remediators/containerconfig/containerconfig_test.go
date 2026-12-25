package containerconfig

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func pod(reason string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "shop", Name: "api-abc-1", Labels: map[string]string{"pod-template-hash": "abc"},
			OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "api-abc"}},
		},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name: "api",
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{
				Reason: reason, Message: `secret "api-database" not found`,
			}},
		}}},
	}
}

func TestMissingSecretIsDiagnosed(t *testing.T) {
	r := New()
	f, err := r.Detect(context.Background(), pod("CreateContainerConfigError"))
	if err != nil || f == nil {
		t.Fatalf("Detect = %v, %v", f, err)
	}
	if f.Workload.String() != "shop/Deployment/api" || f.Container != "api" {
		t.Errorf("finding = %+v", f)
	}
	plan, err := r.Plan(context.Background(), f, nil)
	if err != nil || !plan.ReportOnly || len(plan.Changes) != 0 {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	if !strings.Contains(plan.Summary, `secret "api-database" not found`) {
		t.Errorf("summary = %q", plan.Summary)
	}
}

func TestOtherStatesAreIgnored(t *testing.T) {
	bare := pod("CreateContainerConfigError")
	bare.OwnerReferences = nil
	for _, p := range []*corev1.Pod{pod("ContainerCreating"), pod("CrashLoopBackOff"), bare} {
		if f, err := New().Detect(context.Background(), p); f != nil || err != nil {
			t.Errorf("Detect = %v, %v, want nothing", f, err)
		}
	}
}

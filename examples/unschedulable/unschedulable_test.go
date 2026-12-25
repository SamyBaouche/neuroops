package unschedulable

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/SamyBaouche/neuroops/pkg/remediator/remediatortest"
)

func pod(status corev1.ConditionStatus) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "shop", Name: "api-abc-1", Labels: map[string]string{"pod-template-hash": "abc"},
			OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "api-abc"}},
		},
		Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{
			Type: corev1.PodScheduled, Status: status, Reason: corev1.PodReasonUnschedulable,
			Message: "0/2 nodes are available: 2 Insufficient memory.",
		}}},
	}
}

func TestUnschedulable(t *testing.T) {
	bare := pod(corev1.ConditionFalse)
	bare.OwnerReferences = nil

	remediatortest.Run(t, New(), []remediatortest.Case{
		{
			Name: "no node has enough memory", Object: pod(corev1.ConditionFalse),
			WantFinding: true, WantReportOnly: true, WantSummary: "2 Insufficient memory",
		},
		{Name: "scheduled pod", Object: pod(corev1.ConditionTrue)},
		{Name: "pod without a Deployment", Object: bare},
	})
}

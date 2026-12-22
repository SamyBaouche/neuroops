package crashloop_test

import (
	"context"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
	"github.com/SamyBaouche/neuroops/pkg/remediator/remediatortest"
	"github.com/SamyBaouche/neuroops/pkg/remediators/crashloop"
)

const (
	ns      = "demo"
	newHash = "aaa111"
	oldHash = "bbb222"
)

func replicaSet(hash, revision, image string) *appsv1.ReplicaSet {
	return &appsv1.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       ns,
			Name:            "api-" + hash,
			Annotations:     map[string]string{"deployment.kubernetes.io/revision": revision},
			OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: "api"}},
		},
		Spec: appsv1.ReplicaSetSpec{Template: corev1.PodTemplateSpec{
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "api", Image: image}}},
		}},
	}
}

func crashingPod(image string, restarts int32, waiting string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       ns,
			Name:            "api-" + newHash + "-xyz",
			Labels:          map[string]string{"pod-template-hash": newHash},
			OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "api-" + newHash}},
		},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "api", Image: image}}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name:         "api",
			RestartCount: restarts,
			State:        corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: waiting}},
			LastTerminationState: corev1.ContainerState{
				Terminated: &corev1.ContainerStateTerminated{Reason: "Error", ExitCode: 1},
			},
		}}},
	}
}

func withReplicaSets(rs ...client.Object) *crashloop.Remediator {
	return crashloop.New(fake.NewClientBuilder().WithObjects(rs...).Build())
}

func tagChange(from, to string) []remediator.Change {
	return []remediator.Change{{Path: "containers[api].image.tag", From: from, To: to}}
}

func TestCrashLoop(t *testing.T) {
	twoRevisions := []client.Object{
		replicaSet(newHash, "2", "ghcr.io/acme/api:v2"),
		replicaSet(oldHash, "1", "ghcr.io/acme/api:v1"),
	}

	remediatortest.Run(t, withReplicaSets(twoRevisions...), []remediatortest.Case{
		{
			Name:        "running pod",
			Object:      crashingPod("ghcr.io/acme/api:v2", 0, ""),
			WantFinding: false,
		},
		{
			Name:        "too few restarts",
			Object:      crashingPod("ghcr.io/acme/api:v2", 2, "CrashLoopBackOff"),
			WantFinding: false,
		},
		{
			Name:        "bad new image: roll back the tag",
			Object:      crashingPod("ghcr.io/acme/api:v2", 4, "CrashLoopBackOff"),
			WantFinding: true,
			WantReason:  "CrashLoopBackOff",
			WantChanges: tagChange("v2", "v1"),
		},
		{
			Name:   "disabled by the policy",
			Object: crashingPod("ghcr.io/acme/api:v2", 4, "CrashLoopBackOff"),
			Policy: remediationv1alpha1.RemediationPolicySpec{Remediators: &remediationv1alpha1.RemediatorsSpec{
				CrashLoop: &remediationv1alpha1.CrashLoopSpec{Enabled: new(false)},
			}},
			WantFinding: true,
			WantRefused: true,
		},
	})

	remediatortest.Run(t, withReplicaSets(
		replicaSet(newHash, "2", "registry.local:5000/acme/api-next:v2"),
		replicaSet(oldHash, "1", "registry.local:5000/acme/api:v1"),
	), []remediatortest.Case{{
		Name:        "repository changed too",
		Object:      crashingPod("registry.local:5000/acme/api-next:v2", 4, "CrashLoopBackOff"),
		WantFinding: true,
		WantChanges: []remediator.Change{
			{Path: "containers[api].image.repository", From: "registry.local:5000/acme/api-next",
				To: "registry.local:5000/acme/api"},
			{Path: "containers[api].image.tag", From: "v2", To: "v1"},
		},
	}})

	remediatortest.Run(t, withReplicaSets(replicaSet(newHash, "1", "ghcr.io/acme/api:v1")), []remediatortest.Case{{
		Name:        "first revision: nothing to roll back to",
		Object:      crashingPod("ghcr.io/acme/api:v1", 4, "CrashLoopBackOff"),
		WantFinding: true,
		WantRefused: true,
	}})

	remediatortest.Run(t, withReplicaSets(
		replicaSet(newHash, "3", "ghcr.io/acme/api:v1"),
		replicaSet(oldHash, "2", "ghcr.io/acme/api:v1"),
	), []remediatortest.Case{{
		Name:        "same image as before: config problem, not the image",
		Object:      crashingPod("ghcr.io/acme/api:v1", 4, "CrashLoopBackOff"),
		WantFinding: true,
		WantRefused: true,
	}})
}

func TestExplanationAndOwnership(t *testing.T) {
	ctx := context.Background()
	other := replicaSet("ccc333", "1", "ghcr.io/acme/other:v0")
	other.OwnerReferences[0].Name = "other"
	r := withReplicaSets(replicaSet(newHash, "2", "ghcr.io/acme/api:v2"), other)

	f, err := r.Detect(ctx, crashingPod("ghcr.io/acme/api:v2", 5, "CrashLoopBackOff"))
	if err != nil || f == nil {
		t.Fatalf("Detect = %v, %v", f, err)
	}
	if _, found := f.Evidence["previousImage"]; found {
		t.Fatal("a ReplicaSet of another Deployment must not count as the previous revision")
	}

	r = withReplicaSets(replicaSet(newHash, "2", "ghcr.io/acme/api:v2"), replicaSet(oldHash, "1", "ghcr.io/acme/api:v1"))
	f, _ = r.Detect(ctx, crashingPod("ghcr.io/acme/api:v2", 5, "CrashLoopBackOff"))
	p, err := r.Plan(ctx, f, &remediationv1alpha1.RemediationPolicySpec{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"CrashLoopBackOff", "5 restarts", "Error (exit 1)", "revision 1", "To revert"} {
		if !strings.Contains(p.Explanation, want) {
			t.Errorf("explanation misses %q:\n%s", want, p.Explanation)
		}
	}
	if p.Summary != "Roll api back from v2 to v1 after CrashLoopBackOff" {
		t.Errorf("summary = %q", p.Summary)
	}
}

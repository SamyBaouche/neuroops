package rollout

import (
	"context"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
	"github.com/SamyBaouche/neuroops/pkg/remediator/remediatortest"
)

const (
	ns      = "demo"
	newHash = "aaa111"
	oldHash = "bbb222"
)

func ctr(name, image, memory string) corev1.Container {
	c := corev1.Container{Name: name, Image: image}
	if memory != "" {
		c.Resources.Limits = corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(memory)}
	}
	return c
}

func deployment(stuck bool) *appsv1.Deployment {
	d := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "api"},
		Spec: appsv1.DeploymentSpec{
			Replicas: new(int32(2)),
			Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
				Containers: []corev1.Container{ctr("api", "ghcr.io/acme/api:v2", "256Mi")},
			}},
		},
		Status: appsv1.DeploymentStatus{UpdatedReplicas: 1, ReadyReplicas: 2},
	}
	if stuck {
		d.Status.Conditions = []appsv1.DeploymentCondition{{
			Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse, Reason: ReasonDeadlineExceeded,
			Message: `ReplicaSet "api-aaa111" has timed out progressing.`,
		}}
	}
	return d
}

func replicaSet(hash, revision string, containers ...corev1.Container) *appsv1.ReplicaSet {
	return &appsv1.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       ns,
			Name:            "api-" + hash,
			Annotations:     map[string]string{revisionAnnotation: revision},
			OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: "api"}},
		},
		Spec: appsv1.ReplicaSetSpec{Template: corev1.PodTemplateSpec{
			Spec: corev1.PodSpec{Containers: containers},
		}},
	}
}

func pod(waiting string) *corev1.Pod {
	p := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       ns,
			Name:            "api-" + newHash + "-xyz",
			Labels:          map[string]string{"pod-template-hash": newHash},
			OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "api-" + newHash}},
		},
	}
	if waiting != "" {
		p.Status.ContainerStatuses = []corev1.ContainerStatus{{
			Name: "api", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: waiting}},
		}}
	}
	return p
}

func with(objs ...client.Object) *Remediator {
	return New(fake.NewClientBuilder().WithObjects(objs...).Build())
}

func TestRollout(t *testing.T) {
	imageChanged := []client.Object{
		deployment(true),
		replicaSet(newHash, "2", ctr("api", "ghcr.io/acme/api:v2", "256Mi")),
		replicaSet(oldHash, "1", ctr("api", "ghcr.io/acme/api:v1", "256Mi")),
	}
	remediatortest.Run(t, with(imageChanged...), []remediatortest.Case{
		{
			Name:        "stuck rollout after an image change: revert the tag",
			Object:      pod(""),
			WantFinding: true,
			WantReason:  ReasonDeadlineExceeded,
			WantChanges: []remediator.Change{{Path: "containers[api].image.tag", From: "v2", To: "v1"}},
			WantSummary: "revision 1",
		},
		{
			Name:        "crash loop belongs to the crashloop remediator",
			Object:      pod("CrashLoopBackOff"),
			WantFinding: false,
		},
		{
			Name:   "disabled by the policy",
			Object: pod(""),
			Policy: remediationv1alpha1.RemediationPolicySpec{Remediators: &remediationv1alpha1.RemediatorsSpec{
				Rollout: &remediationv1alpha1.RolloutSpec{Enabled: new(false)},
			}},
			WantFinding: true,
			WantRefused: true,
		},
	})

	remediatortest.Run(t, with(imageChanged[1:]...), []remediatortest.Case{{
		Name:        "deployment gone",
		Object:      pod(""),
		WantFinding: false,
	}})

	healthy := []client.Object{deployment(false), imageChanged[1], imageChanged[2]}
	remediatortest.Run(t, with(healthy...), []remediatortest.Case{{
		Name:        "rollout still progressing",
		Object:      pod(""),
		WantFinding: false,
	}})

	remediatortest.Run(t, with(
		deployment(true),
		replicaSet(newHash, "4", ctr("api", "ghcr.io/acme/api:v1", "8Gi")),
		replicaSet(oldHash, "3", ctr("api", "ghcr.io/acme/api:v1", "256Mi")),
		replicaSet("ccc333", "1", ctr("api", "ghcr.io/acme/api:v0", "128Mi")),
	), []remediatortest.Case{{
		Name:        "requests too large to schedule: revert the memory, against the latest previous revision",
		Object:      pod(""),
		WantFinding: true,
		WantChanges: []remediator.Change{{Path: "containers[api].resources.limits.memory", From: "8Gi", To: "256Mi"}},
	}})

	probe := ctr("api", "ghcr.io/acme/api:v1", "256Mi")
	probe.ReadinessProbe = &corev1.Probe{InitialDelaySeconds: 5}
	remediatortest.Run(t, with(
		deployment(true),
		replicaSet(newHash, "2", probe),
		replicaSet(oldHash, "1", ctr("api", "ghcr.io/acme/api:v1", "256Mi")),
	), []remediatortest.Case{{
		Name:        "probe change: not something a values edit reverts",
		Object:      pod(""),
		WantFinding: true,
		WantRefused: true,
	}})

	remediatortest.Run(t, with(
		deployment(true),
		replicaSet(newHash, "2", ctr("api", "ghcr.io/acme/api:v2", "256Mi"), ctr("proxy", "envoy:2", "")),
		replicaSet(oldHash, "1", ctr("api", "ghcr.io/acme/api:v1", "256Mi"), ctr("proxy", "envoy:1", "")),
	), []remediatortest.Case{{
		Name:        "several containers changed",
		Object:      pod(""),
		WantFinding: true,
		WantRefused: true,
	}})

	remediatortest.Run(t, with(
		deployment(true),
		replicaSet(newHash, "2", ctr("api", "ghcr.io/acme/api:v1", "256Mi")),
		replicaSet(oldHash, "1", ctr("api", "ghcr.io/acme/api:v1", "")),
	), []remediatortest.Case{{
		Name:        "a field added by the rollout cannot be removed by a values edit",
		Object:      pod(""),
		WantFinding: true,
		WantRefused: true,
	}})

	remediatortest.Run(t, with(deployment(true), replicaSet(newHash, "1", ctr("api", "ghcr.io/acme/api:v1", ""))),
		[]remediatortest.Case{{
			Name:        "first revision: nothing to revert to",
			Object:      pod(""),
			WantFinding: true,
			WantRefused: true,
		}})
}

func TestExplanation(t *testing.T) {
	ctx := context.Background()
	r := with(
		deployment(true),
		replicaSet(newHash, "2", ctr("api", "ghcr.io/acme/api:v2", "256Mi")),
		replicaSet(oldHash, "1", ctr("api", "ghcr.io/acme/api:v1", "256Mi")),
	)
	f, err := r.Detect(ctx, pod(""))
	if err != nil || f == nil {
		t.Fatalf("Detect = %v, %v", f, err)
	}
	if f.Evidence["replicas"] != "1 updated, 2 ready, 2 wanted" {
		t.Errorf("replicas evidence = %q", f.Evidence["replicas"])
	}
	p, err := r.Plan(ctx, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"timed out progressing", "revision 2", "`image.tag`: v2 -> v1", "To revert"} {
		if !strings.Contains(p.Explanation, want) {
			t.Errorf("explanation misses %q:\n%s", want, p.Explanation)
		}
	}
}

// Seen on EKS: seconds after a fix was merged, the old condition was still there
// and the fixed Deployment was reported again.
func TestStuckIgnoresAStaleStatus(t *testing.T) {
	d := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Generation: 3},
		Status: appsv1.DeploymentStatus{ObservedGeneration: 2, Conditions: []appsv1.DeploymentCondition{{
			Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse, Reason: ReasonDeadlineExceeded,
		}}},
	}
	if stuck, _ := Stuck(d); stuck {
		t.Error("the condition is about generation 2, not 3")
	}
	d.Status.ObservedGeneration = 3
	if stuck, _ := Stuck(d); !stuck {
		t.Error("an up-to-date condition must be reported")
	}
}

// Seen on EKS: ten seconds after a fix was merged, the condition still named the
// broken ReplicaSet, and the advisor proposed to undo the fix.
func TestDetectIgnoresTheReplicaSetThatWasReplaced(t *testing.T) {
	r := with(
		deployment(true), // its message names api-aaa111
		replicaSet(newHash, "2", ctr("api", "ghcr.io/acme/api:v2", "256Mi")),
		replicaSet(oldHash, "3", ctr("api", "ghcr.io/acme/api:v1", "256Mi")),
	)
	f, err := r.Detect(context.Background(), pod(""))
	if err != nil || f != nil {
		t.Errorf("finding = %+v, err = %v, want none", f, err)
	}
}

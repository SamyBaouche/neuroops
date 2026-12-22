package imagepull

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
)

const (
	ns      = "demo"
	newHash = "aaa111"
	oldHash = "bbb222"
)

func replicaSet(hash, image string) *appsv1.ReplicaSet {
	return &appsv1.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       ns,
			Name:            "api-" + hash,
			OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: "api"}},
		},
		Spec: appsv1.ReplicaSetSpec{Template: corev1.PodTemplateSpec{
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "api", Image: image}}},
		}},
	}
}

func failingPod(image, reason, message string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       ns,
			Name:            "api-" + newHash + "-xyz",
			Labels:          map[string]string{"pod-template-hash": newHash},
			OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "api-" + newHash}},
		},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "api", Image: image}}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name:  "api",
			Image: image,
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: message}},
		}}},
	}
}

func withReplicaSets(rs ...client.Object) *Remediator {
	return New(fake.NewClientBuilder().WithObjects(rs...).Build())
}

const (
	notFoundMsg = `rpc error: code = NotFound desc = failed to pull and unpack image "ghcr.io/acme/api:v1.2.30": not found`
	authMsg     = `failed to authorize: failed to fetch anonymous token: unexpected status: 401 Unauthorized`
	rateMsg     = `429 Too Many Requests - Server message: toomanyrequests: You have reached your pull rate limit`
)

func TestImagePull(t *testing.T) {
	history := []client.Object{
		replicaSet(newHash, "ghcr.io/acme/api:v1.2.30"),
		replicaSet(oldHash, "ghcr.io/acme/api:v1.2.3"),
	}
	remediatortest.Run(t, withReplicaSets(history...), []remediatortest.Case{
		{
			Name:        "running pod",
			Object:      failingPod("ghcr.io/acme/api:v1.2.3", "", ""),
			WantFinding: false,
		},
		{
			Name:        "crash loop is not a pull failure",
			Object:      failingPod("ghcr.io/acme/api:v1.2.3", "CrashLoopBackOff", ""),
			WantFinding: false,
		},
		{
			Name:        "typo in the tag: fix it",
			Object:      failingPod("ghcr.io/acme/api:v1.2.30", "ImagePullBackOff", notFoundMsg),
			WantFinding: true,
			WantReason:  "ImagePullBackOff",
			WantChanges: []remediator.Change{{Path: "containers[api].image.tag", From: "v1.2.30", To: "v1.2.3"}},
			WantSummary: "likely typo",
		},
		{
			Name:           "unknown tag far from known ones: diagnosis only",
			Object:         failingPod("ghcr.io/acme/api:v9-beta", "ErrImagePull", notFoundMsg),
			WantFinding:    true,
			WantReportOnly: true,
			WantSummary:    "not found",
		},
		{
			Name:           "registry credentials",
			Object:         failingPod("ghcr.io/acme/api:v1.2.30", "ImagePullBackOff", authMsg),
			WantFinding:    true,
			WantReportOnly: true,
			WantSummary:    "authentication",
		},
		{
			Name:           "rate limit",
			Object:         failingPod("ghcr.io/acme/api:v1.2.30", "ImagePullBackOff", rateMsg),
			WantFinding:    true,
			WantReportOnly: true,
			WantSummary:    "rate limit",
		},
		{
			Name:           "invalid name",
			Object:         failingPod("ghcr.io/acme/API:v1", "InvalidImageName", "couldn't parse image reference"),
			WantFinding:    true,
			WantReportOnly: true,
			WantSummary:    "invalid image name",
		},
		{
			Name:   "disabled by the policy",
			Object: failingPod("ghcr.io/acme/api:v1.2.30", "ImagePullBackOff", notFoundMsg),
			Policy: remediationv1alpha1.RemediationPolicySpec{Remediators: &remediationv1alpha1.RemediatorsSpec{
				ImagePull: &remediationv1alpha1.ImagePullSpec{Enabled: new(false)},
			}},
			WantFinding: true,
			WantRefused: true,
		},
	})

	other := replicaSet("ccc333", "ghcr.io/acme/api:v1.2.3")
	other.OwnerReferences[0].Name = "other"
	remediatortest.Run(t, withReplicaSets(replicaSet(newHash, "ghcr.io/acme/api:v1.2.30"), other),
		[]remediatortest.Case{{
			Name:           "tags of another Deployment do not count",
			Object:         failingPod("ghcr.io/acme/api:v1.2.30", "ImagePullBackOff", notFoundMsg),
			WantFinding:    true,
			WantReportOnly: true,
		}})
}

func TestDiagnose(t *testing.T) {
	for msg, want := range map[string]string{
		notFoundMsg:                DiagnosisNotFound,
		"manifest unknown":         DiagnosisNotFound,
		authMsg:                    DiagnosisUnauthorized,
		"pull access denied for x": DiagnosisUnauthorized,
		rateMsg:                    DiagnosisRateLimited,
		"dial tcp: i/o timeout":    DiagnosisUnknown,
		"":                         DiagnosisUnknown,
	} {
		if got := diagnose("ErrImagePull", msg); got != want {
			t.Errorf("diagnose(%q) = %q, want %q", msg, got, want)
		}
	}
	if got := diagnose("InvalidImageName", ""); got != DiagnosisInvalidName {
		t.Errorf("InvalidImageName = %q", got)
	}
}

func TestDistanceAndClosest(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{{"", "", 0}, {"v1", "v1", 0}, {"v1.2.30", "v1.2.3", 1}, {"lastest", "latest", 1}, {"v2", "v10", 2}, {"abc", "", 3}} {
		if got := distance(tc.a, tc.b); got != tc.want {
			t.Errorf("distance(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
	if got := closest("v1.2.30", []string{"v1.0.0", "v1.2.3"}); got != "v1.2.3" {
		t.Errorf("closest = %q", got)
	}
	if got := closest("v9-beta", []string{"v1.2.3"}); got != "" {
		t.Errorf("closest far tag = %q, want none", got)
	}
}

func TestPlanTexts(t *testing.T) {
	ctx := context.Background()
	r := withReplicaSets(replicaSet(newHash, "ghcr.io/acme/api:v1.2.30"), replicaSet(oldHash, "ghcr.io/acme/api:v1.2.3"))
	f, err := r.Detect(ctx, failingPod("ghcr.io/acme/api:v1.2.30", "ImagePullBackOff", notFoundMsg))
	if err != nil || f == nil {
		t.Fatalf("Detect = %v, %v", f, err)
	}
	if f.Evidence["knownTags"] != "v1.2.3" {
		t.Errorf("knownTags = %q", f.Evidence["knownTags"])
	}
	p, _ := r.Plan(ctx, f, nil)
	for _, want := range []string{"does not exist", "1 character", "To revert"} {
		if !strings.Contains(p.Explanation, want) {
			t.Errorf("explanation misses %q:\n%s", want, p.Explanation)
		}
	}

	f, _ = r.Detect(ctx, failingPod("ghcr.io/acme/api:v1.2.30", "ImagePullBackOff", authMsg))
	p, _ = r.Plan(ctx, f, nil)
	for _, want := range []string{"imagePullSecrets", "Kubelet message", "401"} {
		if !strings.Contains(p.Explanation, want) {
			t.Errorf("explanation misses %q:\n%s", want, p.Explanation)
		}
	}
	if got := truncate(strings.Repeat("x", 400), maxMessageLen); len([]rune(got)) != maxMessageLen+1 {
		t.Errorf("truncate length = %d", len([]rune(got)))
	}
}

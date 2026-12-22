// Package imagepull diagnoses images that cannot be pulled (ImagePullBackOff,
// ErrImagePull). Most causes need a human (credentials, rate limits), so the
// remediator usually reports a diagnosis. It proposes a fix only for a likely
// typo: a missing tag one or two characters away from a tag this Deployment
// already ran successfully.
package imagepull

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
)

// Name is the identifier used in policies, metrics and branch names.
const Name = "imagepull"

// Diagnoses, from the kubelet's waiting message.
const (
	DiagnosisNotFound     = "not-found"
	DiagnosisUnauthorized = "unauthorized"
	DiagnosisRateLimited  = "rate-limited"
	DiagnosisInvalidName  = "invalid-name"
	DiagnosisUnknown      = "unknown"
)

const (
	evidenceImage        = "image"
	evidenceDiagnosis    = "diagnosis"
	evidenceMessage      = "message"
	evidenceSuggestedTag = "suggestedTag"
	evidenceKnownTags    = "knownTags"

	// maxTypoDistance is how many single-character edits still count as a typo.
	maxTypoDistance = 2
	// maxMessageLen keeps the kubelet message short in events and PRs.
	maxMessageLen = 300
)

var pullReasons = []string{"ImagePullBackOff", "ErrImagePull", "InvalidImageName"}

// Remediator implements remediator.Remediator for image pull failures.
type Remediator struct {
	// Reader lists the Deployment's ReplicaSets to find tags that worked.
	Reader client.Reader
	// Now returns the current time. Tests replace it; nil means time.Now.
	Now func() time.Time
}

var _ remediator.Remediator = (*Remediator)(nil)

// New returns an ImagePull remediator that reads ReplicaSets with reader.
func New(reader client.Reader) *Remediator { return &Remediator{Reader: reader} }

// Name implements remediator.Remediator.
func (r *Remediator) Name() string { return Name }

// Detect reports a Deployment pod whose container cannot pull its image, with
// a diagnosis and, for a missing tag, the closest tag that ran before.
func (r *Remediator) Detect(ctx context.Context, obj client.Object) (*remediator.Finding, error) {
	pod, ok := obj.(*corev1.Pod)
	if !ok {
		return nil, nil
	}
	deployment, currentRS, ok := remediator.DeploymentOf(pod)
	if !ok {
		return nil, nil
	}
	for _, cs := range pod.Status.ContainerStatuses {
		w := cs.State.Waiting
		if w == nil || !slices.Contains(pullReasons, w.Reason) {
			continue
		}
		image := cs.Image
		if image == "" {
			image = containerImage(pod.Spec.Containers, cs.Name)
		}
		evidence := map[string]string{
			evidenceImage:     image,
			evidenceDiagnosis: diagnose(w.Reason, w.Message),
			evidenceMessage:   truncate(w.Message, maxMessageLen),
		}
		if evidence[evidenceDiagnosis] == DiagnosisNotFound {
			if err := r.addSuggestion(ctx, pod.Namespace, deployment, currentRS, cs.Name, image, evidence); err != nil {
				return nil, err
			}
		}
		return &remediator.Finding{
			Remediator: Name,
			Workload:   remediator.Workload{Namespace: pod.Namespace, Kind: "Deployment", Name: deployment},
			Container:  cs.Name,
			Reason:     w.Reason,
			Evidence:   evidence,
			DetectedAt: r.now(),
		}, nil
	}
	return nil, nil
}

// addSuggestion collects the tags of the same repository that other revisions
// of the Deployment ran, and suggests the closest one if it looks like a typo.
func (r *Remediator) addSuggestion(
	ctx context.Context, namespace, deployment, currentRS, container, image string, evidence map[string]string,
) error {
	repo, tag := remediator.SplitImage(image)
	if tag == "" {
		return nil // digest-pinned: no tag to correct
	}
	var list appsv1.ReplicaSetList
	if err := r.Reader.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return fmt.Errorf("list replicasets: %w", err)
	}
	var known []string
	for i := range list.Items {
		rs := &list.Items[i]
		if rs.Name == currentRS || !ownedBy(rs, deployment) {
			continue
		}
		rsRepo, t := remediator.SplitImage(containerImage(rs.Spec.Template.Spec.Containers, container))
		if rsRepo == repo && t != "" && t != tag && !slices.Contains(known, t) {
			known = append(known, t)
		}
	}
	slices.Sort(known)
	if len(known) > 0 {
		evidence[evidenceKnownTags] = strings.Join(known, ",")
	}
	if best := closest(tag, known); best != "" {
		evidence[evidenceSuggestedTag] = best
	}
	return nil
}

// Plan proposes the suggested tag for a likely typo. Every other cause is a
// diagnosis (ReportOnly): there is nothing NeuroOps can safely change in Git.
func (r *Remediator) Plan(
	_ context.Context, f *remediator.Finding, policy *remediationv1alpha1.RemediationPolicySpec,
) (*remediator.Plan, error) {
	if !enabled(policy) {
		return &remediator.Plan{Finding: f, Refused: true,
			RefusedReason: "the imagePull remediator is disabled by the policy"}, nil
	}
	image := f.Evidence[evidenceImage]
	_, tag := remediator.SplitImage(image)

	if suggested := f.Evidence[evidenceSuggestedTag]; suggested != "" {
		return &remediator.Plan{
			Finding: f,
			Summary: fmt.Sprintf("Fix image tag of %s from %s to %s (likely typo)", f.Workload.Name, tag, suggested),
			Explanation: fmt.Sprintf("Container `%s` of Deployment `%s/%s` cannot pull `%s`: the tag does not "+
				"exist.\n\nThis Deployment already ran tag `%s` of the same image, %d character(s) away, so "+
				"`%s` looks like a typo.\n\nCheck that `%s` is the version you meant before merging. To revert, "+
				"set the tag back to `%s`.",
				f.Container, f.Workload.Namespace, f.Workload.Name, image, suggested,
				distance(tag, suggested), tag, suggested, tag),
			Changes: []remediator.Change{{Path: "containers[" + f.Container + "].image.tag", From: tag, To: suggested}},
		}, nil
	}

	summary, advice := diagnosisText(f.Evidence[evidenceDiagnosis], image)
	explanation := fmt.Sprintf("Container `%s` of Deployment `%s/%s` cannot pull `%s` (%s).\n\n%s",
		f.Container, f.Workload.Namespace, f.Workload.Name, image, f.Reason, advice)
	if msg := f.Evidence[evidenceMessage]; msg != "" {
		explanation += "\n\nKubelet message: " + msg
	}
	return &remediator.Plan{
		Finding:     f,
		Summary:     fmt.Sprintf("%s: %s", f.Workload.Name, summary),
		Explanation: explanation,
		ReportOnly:  true,
	}, nil
}

func diagnosisText(diagnosis, image string) (summary, advice string) {
	switch diagnosis {
	case DiagnosisNotFound:
		return "image " + image + " not found",
			"The tag or repository does not exist and no tag this Deployment ran before is close enough to be " +
				"a typo. Check that the image was pushed, or that the CI built it."
	case DiagnosisUnauthorized:
		return "registry refused to pull " + image + " (authentication)",
			"The registry needs credentials. Check imagePullSecrets on the pod or its ServiceAccount, and that " +
				"the secret has not expired. On EKS, check the node role or Pod Identity can read the ECR repository."
	case DiagnosisRateLimited:
		return "registry rate limit hit while pulling " + image,
			"The registry throttled the pull (Docker Hub limits anonymous pulls). Authenticate the pulls or use " +
				"a mirror or pull-through cache, such as ECR pull-through cache."
	case DiagnosisInvalidName:
		return "invalid image name " + image,
			"The image reference is malformed. Check the repository and tag values in the chart."
	default:
		return "cannot pull image " + image,
			"The cause could not be identified from the kubelet message. Check network access from the node " +
				"to the registry."
	}
}

// diagnose classifies the failure from the kubelet's reason and message.
func diagnose(reason, message string) string {
	if reason == "InvalidImageName" {
		return DiagnosisInvalidName
	}
	m := strings.ToLower(message)
	contains := func(subs ...string) bool {
		return slices.ContainsFunc(subs, func(s string) bool { return strings.Contains(m, s) })
	}
	switch {
	case contains("toomanyrequests", "rate limit", "429"):
		return DiagnosisRateLimited
	case contains("unauthorized", "authentication required", "access denied", "denied", "403", "401"):
		return DiagnosisUnauthorized
	case contains("not found", "manifest unknown", "does not exist", "name unknown"):
		return DiagnosisNotFound
	default:
		return DiagnosisUnknown
	}
}

// closest returns the known tag with the smallest edit distance to tag, if it
// is within maxTypoDistance. Ties go to the first tag in sorted order.
func closest(tag string, known []string) string {
	best, bestDist := "", maxTypoDistance+1
	for _, k := range known {
		if d := distance(tag, k); d < bestDist {
			best, bestDist = k, d
		}
	}
	return best
}

// distance is the Levenshtein edit distance between a and b.
func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

func (r *Remediator) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func enabled(policy *remediationv1alpha1.RemediationPolicySpec) bool {
	if policy == nil || policy.Remediators == nil || policy.Remediators.ImagePull == nil ||
		policy.Remediators.ImagePull.Enabled == nil {
		return true
	}
	return *policy.Remediators.ImagePull.Enabled
}

func ownedBy(rs *appsv1.ReplicaSet, deployment string) bool {
	for _, ref := range rs.OwnerReferences {
		if ref.Kind == "Deployment" && ref.Name == deployment {
			return true
		}
	}
	return false
}

func containerImage(containers []corev1.Container, name string) string {
	for _, c := range containers {
		if c.Name == name {
			return c.Image
		}
	}
	return ""
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

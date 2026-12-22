// Package crashloop rolls a crash-looping Deployment back to the image of its
// previous revision, the usual fix when a bad image was just deployed.
package crashloop

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
)

// Name is the identifier used in policies, metrics and branch names.
const Name = "crashloop"

const (
	reasonCrashLoop = "CrashLoopBackOff"
	// minRestarts avoids reacting to a container that crashed once on startup.
	minRestarts = 3

	revisionAnnotation = "deployment.kubernetes.io/revision"

	evidenceCurrentImage     = "currentImage"
	evidencePreviousImage    = "previousImage"
	evidencePreviousRevision = "previousRevision"
	evidenceCurrentRevision  = "currentRevision"
	evidenceRestarts         = "restarts"
	evidenceLastExit         = "lastExit"
)

// +kubebuilder:rbac:groups=apps,resources=replicasets,verbs=get;list;watch

// Remediator implements remediator.Remediator for CrashLoopBackOff.
type Remediator struct {
	// Reader lists the Deployment's ReplicaSets to find the previous revision.
	Reader client.Reader
	// Now returns the current time. Tests replace it; nil means time.Now.
	Now func() time.Time
}

var _ remediator.Remediator = (*Remediator)(nil)

// New returns a CrashLoop remediator that reads ReplicaSets with reader.
func New(reader client.Reader) *Remediator { return &Remediator{Reader: reader} }

// Name implements remediator.Remediator.
func (r *Remediator) Name() string { return Name }

// Detect reports a Deployment pod whose container is in CrashLoopBackOff after
// at least three restarts, with the images of the current and previous
// revisions as evidence.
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
		if w == nil || w.Reason != reasonCrashLoop || cs.RestartCount < minRestarts {
			continue
		}
		evidence := map[string]string{
			evidenceRestarts:     strconv.Itoa(int(cs.RestartCount)),
			evidenceCurrentImage: containerImage(pod.Spec.Containers, cs.Name),
		}
		if t := cs.LastTerminationState.Terminated; t != nil {
			evidence[evidenceLastExit] = fmt.Sprintf("%s (exit %d)", t.Reason, t.ExitCode)
		}
		if err := r.addPreviousRevision(ctx, pod.Namespace, deployment, currentRS, cs.Name, evidence); err != nil {
			return nil, err
		}
		return &remediator.Finding{
			Remediator: Name,
			Workload:   remediator.Workload{Namespace: pod.Namespace, Kind: "Deployment", Name: deployment},
			Container:  cs.Name,
			Reason:     reasonCrashLoop,
			Evidence:   evidence,
			DetectedAt: r.now(),
		}, nil
	}
	return nil, nil
}

// addPreviousRevision finds the ReplicaSet with the highest revision below the
// current one and records its image for the container.
func (r *Remediator) addPreviousRevision(
	ctx context.Context, namespace, deployment, currentRS, container string, evidence map[string]string,
) error {
	var list appsv1.ReplicaSetList
	if err := r.Reader.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return fmt.Errorf("list replicasets: %w", err)
	}
	current := -1
	for i := range list.Items {
		if list.Items[i].Name == currentRS {
			current = revision(&list.Items[i])
		}
	}
	if current < 0 {
		return nil
	}
	evidence[evidenceCurrentRevision] = strconv.Itoa(current)

	best, bestRev := (*appsv1.ReplicaSet)(nil), -1
	for i := range list.Items {
		rs := &list.Items[i]
		if !ownedBy(rs, deployment) {
			continue
		}
		if rev := revision(rs); rev < current && rev > bestRev {
			best, bestRev = rs, rev
		}
	}
	if best != nil {
		evidence[evidencePreviousRevision] = strconv.Itoa(bestRev)
		evidence[evidencePreviousImage] = containerImage(best.Spec.Template.Spec.Containers, container)
	}
	return nil
}

// Plan proposes the previous revision's image. It refuses when there is no
// previous revision, when the previous revision used the same image (the
// crash then comes from config, not the image), or for digest-pinned images.
func (r *Remediator) Plan(
	_ context.Context, f *remediator.Finding, policy *remediationv1alpha1.RemediationPolicySpec,
) (*remediator.Plan, error) {
	refuse := func(reason string) *remediator.Plan {
		return &remediator.Plan{Finding: f, Refused: true, RefusedReason: reason}
	}
	if !enabled(policy) {
		return refuse("the crashLoop remediator is disabled by the policy"), nil
	}
	current, previous := f.Evidence[evidenceCurrentImage], f.Evidence[evidencePreviousImage]
	switch {
	case previous == "":
		return refuse("no previous revision to roll back to: this needs a human"), nil
	case previous == current:
		return refuse(fmt.Sprintf("the previous revision used the same image %s: the crash likely comes "+
			"from configuration, not the image", current)), nil
	case strings.Contains(current, "@") || strings.Contains(previous, "@"):
		return refuse("digest-pinned images are not rolled back automatically yet"), nil
	}

	curRepo, curTag := splitImage(current)
	prevRepo, prevTag := splitImage(previous)
	prefix := "containers[" + f.Container + "]."
	var changes []remediator.Change
	if curRepo != prevRepo {
		changes = append(changes, remediator.Change{Path: prefix + "image.repository", From: curRepo, To: prevRepo})
	}
	changes = append(changes, remediator.Change{Path: prefix + "image.tag", From: curTag, To: prevTag})

	return &remediator.Plan{
		Finding: f,
		Summary: fmt.Sprintf("Roll %s back from %s to %s after CrashLoopBackOff",
			f.Workload.Name, curTag, prevTag),
		Explanation: explanation(f, current, previous),
		Changes:     changes,
	}, nil
}

func (r *Remediator) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func enabled(policy *remediationv1alpha1.RemediationPolicySpec) bool {
	if policy == nil || policy.Remediators == nil || policy.Remediators.CrashLoop == nil ||
		policy.Remediators.CrashLoop.Enabled == nil {
		return true
	}
	return *policy.Remediators.CrashLoop.Enabled
}

func revision(rs *appsv1.ReplicaSet) int {
	n, err := strconv.Atoi(rs.Annotations[revisionAnnotation])
	if err != nil {
		return -1
	}
	return n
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

// splitImage splits registry/repo:tag into repository and tag ("latest" when
// no tag). A port in the registry host is not mistaken for a tag.
func splitImage(image string) (string, string) {
	slash := strings.LastIndex(image, "/")
	if colon := strings.LastIndex(image, ":"); colon > slash {
		return image[:colon], image[colon+1:]
	}
	return image, "latest"
}

func explanation(f *remediator.Finding, current, previous string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Container `%s` of Deployment `%s/%s` is in CrashLoopBackOff after %s restarts",
		f.Container, f.Workload.Namespace, f.Workload.Name, f.Evidence[evidenceRestarts])
	if last := f.Evidence[evidenceLastExit]; last != "" {
		fmt.Fprintf(&b, " (last exit: %s)", last)
	}
	fmt.Fprintf(&b, ". It started crashing with revision %s, image `%s`.\n\n",
		f.Evidence[evidenceCurrentRevision], current)
	fmt.Fprintf(&b, "Proposed fix: roll back to the image of revision %s, `%s`, the last version before "+
		"this rollout.\n\n", f.Evidence[evidencePreviousRevision], previous)
	b.WriteString("This buys time, it does not fix the new version: look at the logs of the crashing " +
		"container before deploying it again.\n\nTo revert, set the image back to `" + current + "`.")
	return b.String()
}

// Package rollout reverts the last change of a Deployment whose rollout is
// stuck: the new pods never become ready and Kubernetes marks the rollout
// ProgressDeadlineExceeded. Typical causes are a failing readiness probe or
// requests too large to schedule.
//
// It proposes going back to the previous revision's image and resources, the
// values a Helm chart controls. Crash loops and image pull failures have their
// own remediators, so pods showing them are left to those.
package rollout

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"sigs.k8s.io/controller-runtime/pkg/client"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
)

// Name is the identifier used in policies, metrics and branch names.
const Name = "rollout"

// ReasonDeadlineExceeded is the Deployment condition reason of a stuck rollout.
const ReasonDeadlineExceeded = "ProgressDeadlineExceeded"

const (
	revisionAnnotation = "deployment.kubernetes.io/revision"

	evidenceMessage          = "rolloutStatus"
	evidenceReplicas         = "replicas"
	evidenceCurrentRevision  = "currentRevision"
	evidencePreviousRevision = "previousRevision"
	evidenceChanged          = "changedContainers"
)

// handledElsewhere are waiting reasons that another remediator owns.
var handledElsewhere = []string{
	"CrashLoopBackOff", "ImagePullBackOff", "ErrImagePull", "InvalidImageName",
	"CreateContainerConfigError", "CreateContainerError", "RunContainerError",
}

// Remediator implements remediator.Remediator for stuck rollouts.
type Remediator struct {
	// Reader reads the Deployment and lists its ReplicaSets.
	Reader client.Reader
	// Now returns the current time. Tests replace it; nil means time.Now.
	Now func() time.Time
}

var _ remediator.Remediator = (*Remediator)(nil)

// New returns a rollout remediator that reads with reader.
func New(reader client.Reader) *Remediator { return &Remediator{Reader: reader} }

// Name implements remediator.Remediator.
func (r *Remediator) Name() string { return Name }

// Stuck reports whether a Deployment's rollout passed its progress deadline.
//
// Right after a change, the conditions still describe the previous version until
// the Deployment controller has seen the new one: they say nothing yet.
func Stuck(d *appsv1.Deployment) (bool, string) {
	if d.Status.ObservedGeneration < d.Generation {
		return false, ""
	}
	for _, c := range d.Status.Conditions {
		if c.Type == appsv1.DeploymentProgressing && c.Status == corev1.ConditionFalse &&
			c.Reason == ReasonDeadlineExceeded {
			return true, c.Message
		}
	}
	return false, ""
}

// aboutAnother reports whether a deadline message names another ReplicaSet than
// the current one. Going back to a ReplicaSet that already exists keeps the old
// condition until its pods progress: the version that just replaced the broken
// one is not stuck.
func aboutAnother(message, current string) bool {
	return strings.HasPrefix(message, `ReplicaSet "`) && !strings.HasPrefix(message, `ReplicaSet "`+current+`"`)
}

// Detect reports a pod of a Deployment whose rollout is stuck. The finding
// carries the two ReplicaSet templates so Plan can diff them.
func (r *Remediator) Detect(ctx context.Context, obj client.Object) (*remediator.Finding, error) {
	pod, ok := obj.(*corev1.Pod)
	if !ok {
		return nil, nil
	}
	name, _, ok := remediator.DeploymentOf(pod)
	if !ok || handledByAnother(pod) {
		return nil, nil
	}
	var d appsv1.Deployment
	if err := r.Reader.Get(ctx, client.ObjectKey{Namespace: pod.Namespace, Name: name}, &d); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	stuck, message := Stuck(&d)
	if !stuck {
		return nil, nil
	}

	current, previous, err := r.lastTwoRevisions(ctx, &d)
	if err != nil {
		return nil, err
	}
	if current != nil && aboutAnother(message, current.Name) {
		return nil, nil
	}
	evidence := map[string]string{
		evidenceMessage: message,
		evidenceReplicas: fmt.Sprintf("%d updated, %d ready, %d wanted",
			d.Status.UpdatedReplicas, d.Status.ReadyReplicas, replicas(&d)),
	}
	container := firstContainer(&d)
	if current != nil {
		evidence[evidenceCurrentRevision] = strconv.Itoa(revision(current))
	}
	if current != nil && previous != nil {
		evidence[evidencePreviousRevision] = strconv.Itoa(revision(previous))
		changed := changedContainers(current, previous)
		if len(changed) > 0 {
			container = changed[0]
			evidence[evidenceChanged] = strings.Join(changed, ",")
		}
		for k, v := range containerValues(current, container) {
			evidence["current."+k] = v
		}
		for k, v := range containerValues(previous, container) {
			evidence["previous."+k] = v
		}
	}
	return &remediator.Finding{
		Remediator: Name,
		Workload:   remediator.Workload{Namespace: d.Namespace, Kind: "Deployment", Name: d.Name},
		Container:  container,
		Reason:     ReasonDeadlineExceeded,
		Evidence:   evidence,
		DetectedAt: r.now(),
	}, nil
}

// Plan proposes the previous revision's values for the one container that
// changed. It refuses when there is nothing to revert to, when several
// containers changed, or when the change is outside image and resources
// (probes, env...), which a Helm values edit cannot reliably undo.
func (r *Remediator) Plan(
	_ context.Context, f *remediator.Finding, policy *remediationv1alpha1.RemediationPolicySpec,
) (*remediator.Plan, error) {
	refuse := func(reason string) *remediator.Plan {
		return &remediator.Plan{Finding: f, Refused: true, RefusedReason: reason}
	}
	if !enabled(policy) {
		return refuse("the rollout remediator is disabled by the policy"), nil
	}
	if f.Evidence[evidencePreviousRevision] == "" {
		return refuse("no previous revision to revert to: this needs a human"), nil
	}
	changed := f.Evidence[evidenceChanged]
	if strings.Contains(changed, ",") {
		return refuse("several containers changed in this rollout (" + changed + "): revert it by hand " +
			"with kubectl rollout undo, then fix the chart"), nil
	}

	var changes []remediator.Change
	prefix := "containers[" + f.Container + "]."
	for _, field := range fields {
		cur, prev := f.Evidence["current."+field], f.Evidence["previous."+field]
		if cur == prev {
			continue
		}
		if prev == "" {
			return refuse(fmt.Sprintf("the rollout added %s=%s, and a values edit cannot remove it: "+
				"revert it by hand", field, cur)), nil
		}
		changes = append(changes, remediator.Change{Path: prefix + field, From: cur, To: prev})
	}
	if len(changes) == 0 {
		return refuse("the last change is not an image or resources change (probe, env, command...): " +
			"revert it by hand with kubectl rollout undo"), nil
	}

	return &remediator.Plan{
		Finding: f,
		Summary: fmt.Sprintf("Revert %s to revision %s after its rollout got stuck",
			f.Workload.Name, f.Evidence[evidencePreviousRevision]),
		Explanation: explanation(f, changes),
		Changes:     changes,
	}, nil
}

// fields are the container values a Helm chart typically controls, in the
// order they appear in a pull request.
var fields = []string{
	"image.repository", "image.tag",
	"resources.requests.cpu", "resources.requests.memory",
	"resources.limits.cpu", "resources.limits.memory",
}

// containerValues flattens a container's image and resources into fields.
func containerValues(rs *appsv1.ReplicaSet, container string) map[string]string {
	out := map[string]string{}
	for _, c := range rs.Spec.Template.Spec.Containers {
		if c.Name != container {
			continue
		}
		repo, tag := remediator.SplitImage(c.Image)
		out["image.repository"], out["image.tag"] = repo, tag
		for kind, list := range map[string]corev1.ResourceList{
			"requests": c.Resources.Requests, "limits": c.Resources.Limits,
		} {
			for _, res := range []corev1.ResourceName{corev1.ResourceCPU, corev1.ResourceMemory} {
				if q, ok := list[res]; ok {
					out["resources."+kind+"."+string(res)] = q.String()
				}
			}
		}
	}
	return out
}

// changedContainers lists the containers whose full spec differs between the
// two revisions, sorted.
func changedContainers(current, previous *appsv1.ReplicaSet) []string {
	prev := map[string]corev1.Container{}
	for _, c := range previous.Spec.Template.Spec.Containers {
		prev[c.Name] = c
	}
	var changed []string
	for _, c := range current.Spec.Template.Spec.Containers {
		p, ok := prev[c.Name]
		if !ok || !equalContainer(c, p) {
			changed = append(changed, c.Name)
		}
	}
	slices.Sort(changed)
	return changed
}

func equalContainer(a, b corev1.Container) bool {
	return equality.Semantic.DeepEqual(a, b)
}

// lastTwoRevisions returns the Deployment's newest ReplicaSet and the one
// before it (nil when there is none).
func (r *Remediator) lastTwoRevisions(
	ctx context.Context, d *appsv1.Deployment,
) (current, previous *appsv1.ReplicaSet, err error) {
	owned, err := Revisions(ctx, r.Reader, d.Namespace, d.Name)
	if err != nil {
		return nil, nil, err
	}
	if len(owned) > 0 {
		current = owned[0]
	}
	if len(owned) > 1 {
		previous = owned[1]
	}
	return current, previous, nil
}

// Revisions returns the ReplicaSets of a Deployment, newest revision first.
func Revisions(ctx context.Context, reader client.Reader, namespace, deployment string) ([]*appsv1.ReplicaSet, error) {
	var list appsv1.ReplicaSetList
	if err := reader.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("list replicasets: %w", err)
	}
	var owned []*appsv1.ReplicaSet
	for i := range list.Items {
		if ownedBy(&list.Items[i], deployment) && revision(&list.Items[i]) > 0 {
			owned = append(owned, &list.Items[i])
		}
	}
	slices.SortFunc(owned, func(a, b *appsv1.ReplicaSet) int { return revision(b) - revision(a) })
	return owned, nil
}

func handledByAnother(pod *corev1.Pod) bool {
	for _, cs := range pod.Status.ContainerStatuses {
		if w := cs.State.Waiting; w != nil && slices.Contains(handledElsewhere, w.Reason) {
			return true
		}
	}
	return false
}

func explanation(f *remediator.Finding, changes []remediator.Change) string {
	var b strings.Builder
	fmt.Fprintf(&b, "The rollout of Deployment `%s/%s` to revision %s is stuck: %s (%s).\n\n",
		f.Workload.Namespace, f.Workload.Name, f.Evidence[evidenceCurrentRevision],
		f.Evidence[evidenceMessage], f.Evidence[evidenceReplicas])
	fmt.Fprintf(&b, "Revision %s changed container `%s`. Proposed fix: go back to the values of revision %s:\n\n",
		f.Evidence[evidenceCurrentRevision], f.Container, f.Evidence[evidencePreviousRevision])
	for _, c := range changes {
		fmt.Fprintf(&b, "- `%s`: %s -> %s\n", strings.TrimPrefix(c.Path, "containers["+f.Container+"]."), c.From, c.To)
	}
	b.WriteString("\nThe old pods are still serving traffic, so this is not an outage yet. Check why the new " +
		"pods never became ready (readiness probe, scheduling) before trying the change again.\n\n" +
		"To revert this pull request, restore the values above.")
	return b.String()
}

func (r *Remediator) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func enabled(policy *remediationv1alpha1.RemediationPolicySpec) bool {
	if policy == nil || policy.Remediators == nil || policy.Remediators.Rollout == nil ||
		policy.Remediators.Rollout.Enabled == nil {
		return true
	}
	return *policy.Remediators.Rollout.Enabled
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

func replicas(d *appsv1.Deployment) int32 {
	if d.Spec.Replicas == nil {
		return 1
	}
	return *d.Spec.Replicas
}

func firstContainer(d *appsv1.Deployment) string {
	if cs := d.Spec.Template.Spec.Containers; len(cs) > 0 {
		return cs[0].Name
	}
	return ""
}

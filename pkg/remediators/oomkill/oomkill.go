// Package oomkill raises the memory limit of containers killed for running
// out of memory (OOMKilled), within the cap set by the RemediationPolicy.
package oomkill

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/controller-runtime/pkg/client"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
)

// Name is the identifier used in policies, metrics and branch names.
const Name = "oomkill"

const (
	reasonOOMKilled = "OOMKilled"
	mebibyte        = int64(1 << 20)

	// Defaults, used when the policy does not set a value. They match the
	// CRD defaults so a policy created without the field behaves the same.
	defaultIncreasePercent = int32(50)
	defaultMaxMemory       = "2Gi"

	evidenceMemoryLimit = "memoryLimit"
	evidenceRestarts    = "restarts"
	evidenceExitCode    = "exitCode"
)

// Remediator implements remediator.Remediator for OOMKilled containers.
type Remediator struct {
	// Now returns the current time. Tests replace it; nil means time.Now.
	Now func() time.Time
}

var _ remediator.Remediator = (*Remediator)(nil)

// New returns an OOMKill remediator.
func New() *Remediator { return &Remediator{} }

// Name implements remediator.Remediator.
func (r *Remediator) Name() string { return Name }

// Detect reports a pod whose container was OOMKilled, when the pod belongs to
// a Deployment. Other owners (StatefulSet, Job, bare pods) are ignored for now.
func (r *Remediator) Detect(_ context.Context, obj client.Object) (*remediator.Finding, error) {
	pod, ok := obj.(*corev1.Pod)
	if !ok {
		return nil, nil
	}
	deployment, ok := deploymentName(pod)
	if !ok {
		return nil, nil
	}

	for _, cs := range pod.Status.ContainerStatuses {
		term := oomTermination(cs)
		if term == nil {
			continue
		}
		evidence := map[string]string{
			evidenceRestarts: strconv.Itoa(int(cs.RestartCount)),
			evidenceExitCode: strconv.Itoa(int(term.ExitCode)),
		}
		if limit, found := memoryLimit(pod, cs.Name); found {
			evidence[evidenceMemoryLimit] = limit.String()
		}
		return &remediator.Finding{
			Remediator: Name,
			Workload:   remediator.Workload{Namespace: pod.Namespace, Kind: "Deployment", Name: deployment},
			Container:  cs.Name,
			Reason:     reasonOOMKilled,
			Evidence:   evidence,
			DetectedAt: r.now(),
		}, nil
	}
	return nil, nil
}

// Plan proposes a higher memory limit: current x (1 + increasePercent/100),
// rounded up to the next MiB and capped at maxMemory. It refuses when the
// remediator is disabled, the container has no limit, or the limit is
// already at the cap.
func (r *Remediator) Plan(
	_ context.Context, f *remediator.Finding, policy *remediationv1alpha1.RemediationPolicySpec,
) (*remediator.Plan, error) {
	enabled, increasePercent, maxMemory, err := settings(policy)
	if err != nil {
		return nil, err
	}
	refuse := func(reason string) *remediator.Plan {
		return &remediator.Plan{Finding: f, Refused: true, RefusedReason: reason}
	}

	if !enabled {
		return refuse("the oomKill remediator is disabled by the policy"), nil
	}
	currentText, found := f.Evidence[evidenceMemoryLimit]
	if !found {
		return refuse(fmt.Sprintf("container %q has no memory limit: set one before NeuroOps can size it", f.Container)), nil
	}
	current, err := resource.ParseQuantity(currentText)
	if err != nil {
		return nil, fmt.Errorf("parse current memory limit %q: %w", currentText, err)
	}
	if current.Cmp(maxMemory) >= 0 {
		return refuse(fmt.Sprintf("memory limit %s is already at or above the policy cap %s: "+
			"this needs a human (memory leak or larger cap)", current.String(), maxMemory.String())), nil
	}

	proposedBytes := roundUpToMiB(current.Value() * int64(100+increasePercent) / 100)
	capped := false
	if proposedBytes > maxMemory.Value() {
		proposedBytes = maxMemory.Value()
		capped = true
	}
	proposed := resource.NewQuantity(proposedBytes, resource.BinarySI)

	return &remediator.Plan{
		Finding: f,
		Summary: fmt.Sprintf("Raise %s memory limit from %s to %s after OOMKilled",
			f.Workload.Name, current.String(), proposed.String()),
		Explanation: explanation(f, current, *proposed, increasePercent, maxMemory, capped),
		Changes: []remediator.Change{{
			Path: fmt.Sprintf("containers[%s].resources.limits.memory", f.Container),
			From: current.String(),
			To:   proposed.String(),
		}},
	}, nil
}

func (r *Remediator) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// oomTermination returns the OOMKilled termination of a container, current or
// last, or nil.
func oomTermination(cs corev1.ContainerStatus) *corev1.ContainerStateTerminated {
	if t := cs.State.Terminated; t != nil && t.Reason == reasonOOMKilled {
		return t
	}
	if t := cs.LastTerminationState.Terminated; t != nil && t.Reason == reasonOOMKilled {
		return t
	}
	return nil
}

// deploymentName finds the Deployment behind a pod without an API call: the
// owning ReplicaSet is named <deployment>-<pod-template-hash>.
func deploymentName(pod *corev1.Pod) (string, bool) {
	hash := pod.Labels[appsv1.DefaultDeploymentUniqueLabelKey]
	for _, ref := range pod.OwnerReferences {
		if ref.Kind != "ReplicaSet" || hash == "" {
			continue
		}
		if name, found := strings.CutSuffix(ref.Name, "-"+hash); found && name != "" {
			return name, true
		}
	}
	return "", false
}

func memoryLimit(pod *corev1.Pod, container string) (resource.Quantity, bool) {
	for _, c := range pod.Spec.Containers {
		if c.Name != container {
			continue
		}
		q, found := c.Resources.Limits[corev1.ResourceMemory]
		return q, found && !q.IsZero()
	}
	return resource.Quantity{}, false
}

// settings reads the policy, falling back to the CRD defaults.
func settings(policy *remediationv1alpha1.RemediationPolicySpec) (bool, int32, resource.Quantity, error) {
	enabled, percent := true, defaultIncreasePercent
	maxMemory, err := resource.ParseQuantity(defaultMaxMemory)
	if err != nil {
		return false, 0, resource.Quantity{}, err
	}
	if policy == nil || policy.Remediators == nil || policy.Remediators.OOMKill == nil {
		return enabled, percent, maxMemory, nil
	}
	o := policy.Remediators.OOMKill
	if o.Enabled != nil {
		enabled = *o.Enabled
	}
	if o.IncreasePercent != nil {
		percent = *o.IncreasePercent
	}
	if o.MaxMemory != nil {
		maxMemory = *o.MaxMemory
	}
	return enabled, percent, maxMemory, nil
}

func roundUpToMiB(bytes int64) int64 {
	return (bytes + mebibyte - 1) / mebibyte * mebibyte
}

func explanation(
	f *remediator.Finding, current, proposed resource.Quantity, percent int32, maxMemory resource.Quantity, capped bool,
) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Container `%s` of Deployment `%s/%s` was OOMKilled: it used more than its "+
		"memory limit of %s and the kernel killed it (exit code %s, %s restarts).\n\n",
		f.Container, f.Workload.Namespace, f.Workload.Name, current.String(),
		f.Evidence[evidenceExitCode], f.Evidence[evidenceRestarts])
	fmt.Fprintf(&b, "Proposed fix: raise the limit by %d%% to %s.", percent, proposed.String())
	if capped {
		fmt.Fprintf(&b, " Capped at the policy maximum of %s.", maxMemory.String())
	}
	b.WriteString("\n\nIf the container keeps getting OOMKilled after this change, it may be leaking memory: " +
		"look at its memory graph before raising the limit again.\n\n" +
		"To revert, set the limit back to " + current.String() + ".")
	return b.String()
}

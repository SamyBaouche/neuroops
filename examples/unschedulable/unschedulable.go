// Package unschedulable reports pods that no node can run.
package unschedulable

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
)

// Name is the identifier used in metrics and events.
const Name = "unschedulable"

const evidenceScheduler = "schedulerMessage"

// Remediator implements remediator.Remediator.
type Remediator struct{}

var _ remediator.Remediator = (*Remediator)(nil)

// New returns the remediator.
func New() *Remediator { return &Remediator{} }

// Name implements remediator.Remediator.
func (*Remediator) Name() string { return Name }

// Detect reports a pod the scheduler could not place.
func (*Remediator) Detect(_ context.Context, obj client.Object) (*remediator.Finding, error) {
	pod, ok := obj.(*corev1.Pod)
	if !ok {
		return nil, nil
	}
	deployment, _, ok := remediator.DeploymentOf(pod)
	if !ok {
		return nil, nil
	}
	for _, c := range pod.Status.Conditions {
		if c.Type != corev1.PodScheduled || c.Status != corev1.ConditionFalse ||
			c.Reason != corev1.PodReasonUnschedulable {
			continue
		}
		return &remediator.Finding{
			Remediator: Name,
			Workload:   remediator.Workload{Namespace: pod.Namespace, Kind: "Deployment", Name: deployment},
			Reason:     c.Reason,
			Evidence:   map[string]string{evidenceScheduler: c.Message},
			DetectedAt: time.Now(),
		}, nil
	}
	return nil, nil
}

// Plan returns a diagnosis: the right fix (a smaller request, a bigger node, a
// toleration) depends on the cluster.
func (*Remediator) Plan(
	_ context.Context, f *remediator.Finding, _ *remediationv1alpha1.RemediationPolicySpec,
) (*remediator.Plan, error) {
	return &remediator.Plan{
		Finding:    f,
		ReportOnly: true,
		Summary:    fmt.Sprintf("%s cannot be scheduled: %s", f.Workload.Name, f.Evidence[evidenceScheduler]),
	}, nil
}

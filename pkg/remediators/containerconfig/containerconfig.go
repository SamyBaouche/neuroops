// Package containerconfig reports containers that Kubernetes cannot create or
// start: a missing Secret or ConfigMap, a wrong command. No rule can write the
// missing piece, so it only diagnoses; the AI advisor explains how to fix it.
package containerconfig

import (
	"context"
	"fmt"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
)

// Name is the identifier used in metrics and events.
const Name = "containerconfig"

const evidenceMessage = "kubeletMessage"

var reasons = []string{"CreateContainerConfigError", "CreateContainerError", "RunContainerError"}

// Remediator implements remediator.Remediator.
type Remediator struct{}

var _ remediator.Remediator = (*Remediator)(nil)

// New returns the remediator.
func New() *Remediator { return &Remediator{} }

// Name implements remediator.Remediator.
func (*Remediator) Name() string { return Name }

// Detect reports the first container the kubelet cannot create or start.
func (*Remediator) Detect(_ context.Context, obj client.Object) (*remediator.Finding, error) {
	pod, ok := obj.(*corev1.Pod)
	if !ok {
		return nil, nil
	}
	name, _, ok := remediator.DeploymentOf(pod)
	if !ok {
		return nil, nil
	}
	for _, cs := range pod.Status.ContainerStatuses {
		w := cs.State.Waiting
		if w == nil || !slices.Contains(reasons, w.Reason) {
			continue
		}
		return &remediator.Finding{
			Remediator: Name,
			Workload:   remediator.Workload{Namespace: pod.Namespace, Kind: "Deployment", Name: name},
			Container:  cs.Name,
			Reason:     w.Reason,
			Evidence:   map[string]string{evidenceMessage: w.Message},
			DetectedAt: time.Now(),
		}, nil
	}
	return nil, nil
}

// Plan returns a diagnosis: there is nothing safe to change without knowing
// what the missing piece should contain.
func (*Remediator) Plan(
	_ context.Context, f *remediator.Finding, _ *remediationv1alpha1.RemediationPolicySpec,
) (*remediator.Plan, error) {
	return &remediator.Plan{
		Finding:    f,
		ReportOnly: true,
		Summary: fmt.Sprintf("%s: container %s cannot start (%s): %s",
			f.Workload.Name, f.Container, f.Reason, f.Evidence[evidenceMessage]),
	}, nil
}

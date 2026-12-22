package remediator

import (
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

// DeploymentOf finds the Deployment behind a pod without an API call: the
// owning ReplicaSet is named <deployment>-<pod-template-hash>. It returns the
// Deployment and ReplicaSet names, or ok=false for pods not owned by a
// Deployment (StatefulSet, Job, bare pods).
func DeploymentOf(pod *corev1.Pod) (deployment, replicaSet string, ok bool) {
	hash := pod.Labels[appsv1.DefaultDeploymentUniqueLabelKey]
	if hash == "" {
		return "", "", false
	}
	for _, ref := range pod.OwnerReferences {
		if ref.Kind != "ReplicaSet" {
			continue
		}
		if name, found := strings.CutSuffix(ref.Name, "-"+hash); found && name != "" {
			return name, ref.Name, true
		}
	}
	return "", "", false
}

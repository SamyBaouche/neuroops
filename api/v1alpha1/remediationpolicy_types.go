/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// Mode controls what NeuroOps does with a planned fix.
// +kubebuilder:validation:Enum=dry-run;pr;auto
type Mode string

const (
	// ModeDryRun only reports: Kubernetes event and optional Slack message.
	ModeDryRun Mode = "dry-run"
	// ModePR opens a pull request on the GitOps repository.
	ModePR Mode = "pr"
	// ModeAuto patches the workload directly. Opt-in only.
	ModeAuto Mode = "auto"
)

// RemediationPolicySpec defines which failures NeuroOps fixes, where, and how.
// +kubebuilder:validation:XValidation:rule="!has(self.mode) || self.mode != 'pr' || has(self.gitops)",message="gitops is required when mode is pr"
// +kubebuilder:validation:XValidation:rule="!has(self.mode) || self.mode != 'auto' || (has(self.guardrails) && has(self.guardrails.allowAuto) && self.guardrails.allowAuto)",message="auto mode needs guardrails.allowAuto: true"
type RemediationPolicySpec struct {
	// mode is what happens with a planned fix: dry-run (report only), pr (open a
	// pull request) or auto (patch the cluster directly).
	// +kubebuilder:default=dry-run
	// +optional
	Mode Mode `json:"mode,omitempty"`

	// namespaceSelector selects the namespaces this policy applies to.
	// Empty selects every namespace. kube-* namespaces are always excluded.
	// +optional
	NamespaceSelector *metav1.LabelSelector `json:"namespaceSelector,omitempty"`

	// remediators configures each remediator. Missing fields take their defaults.
	// +kubebuilder:default={}
	// +optional
	Remediators *RemediatorsSpec `json:"remediators,omitempty"`

	// gitops tells NeuroOps where to open pull requests. Required in pr mode.
	// +optional
	GitOps *GitOpsSpec `json:"gitops,omitempty"`

	// guardrails are hard limits that apply to every remediator.
	// +kubebuilder:default={}
	// +optional
	Guardrails *GuardrailsSpec `json:"guardrails,omitempty"`
}

// GuardrailsSpec holds the limits that make NeuroOps safe to run: a plan that
// breaks one is refused, whatever the remediator proposed.
type GuardrailsSpec struct {
	// excludedNamespaces are never touched, even when namespaceSelector matches
	// them. kube-* namespaces and the operator's own namespace are always excluded.
	// +listType=set
	// +optional
	ExcludedNamespaces []string `json:"excludedNamespaces,omitempty"`

	// maxPullRequestsPerHour caps the pull requests opened per namespace in any
	// rolling hour, so a flapping workload cannot flood the repository.
	// +kubebuilder:default=3
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	// +optional
	MaxPullRequestsPerHour *int32 `json:"maxPullRequestsPerHour,omitempty"`

	// maxMemory caps any memory value a plan proposes (limits and requests).
	// +kubebuilder:default="4Gi"
	// +optional
	MaxMemory *resource.Quantity `json:"maxMemory,omitempty"`

	// maxReplicas caps any replica count a plan proposes.
	// +kubebuilder:default=10
	// +kubebuilder:validation:Minimum=1
	// +optional
	MaxReplicas *int32 `json:"maxReplicas,omitempty"`

	// allowAuto must be true to use mode auto, so the cluster is never patched
	// directly by accident.
	// +optional
	AllowAuto bool `json:"allowAuto,omitempty"`
}

// RemediatorsSpec holds the per-remediator settings.
type RemediatorsSpec struct {
	// oomKill raises the memory limit of containers killed for running out of memory.
	// +kubebuilder:default={}
	// +optional
	OOMKill *OOMKillSpec `json:"oomKill,omitempty"`

	// crashLoop rolls a crash-looping Deployment back to the image of its
	// previous revision.
	// +kubebuilder:default={}
	// +optional
	CrashLoop *CrashLoopSpec `json:"crashLoop,omitempty"`

	// imagePull diagnoses images that cannot be pulled (ImagePullBackOff).
	// +kubebuilder:default={}
	// +optional
	ImagePull *ImagePullSpec `json:"imagePull,omitempty"`

	// rollout reverts the last change of a Deployment whose rollout is stuck
	// (ProgressDeadlineExceeded).
	// +kubebuilder:default={}
	// +optional
	Rollout *RolloutSpec `json:"rollout,omitempty"`
}

// RolloutSpec configures the failed rollout remediator.
type RolloutSpec struct {
	// enabled turns the remediator on or off.
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
}

// ImagePullSpec configures the ImagePullBackOff remediator.
type ImagePullSpec struct {
	// enabled turns the remediator on or off.
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
}

// CrashLoopSpec configures the CrashLoopBackOff remediator.
type CrashLoopSpec struct {
	// enabled turns the remediator on or off.
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
}

// OOMKillSpec configures the OOMKilled remediator.
type OOMKillSpec struct {
	// enabled turns the remediator on or off.
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// increasePercent is how much the memory limit grows on each fix.
	// +kubebuilder:default=50
	// +kubebuilder:validation:Minimum=10
	// +kubebuilder:validation:Maximum=300
	// +optional
	IncreasePercent *int32 `json:"increasePercent,omitempty"`

	// maxMemory is the hard cap. NeuroOps never proposes a limit above it.
	// +kubebuilder:default="2Gi"
	// +optional
	MaxMemory *resource.Quantity `json:"maxMemory,omitempty"`
}

// GitOpsSpec describes the repository that holds the workloads' manifests.
type GitOpsSpec struct {
	// repository is the GitHub repository, as owner/name.
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`
	// +required
	Repository string `json:"repository"`

	// baseBranch is the branch pull requests target.
	// +kubebuilder:default=main
	// +optional
	BaseBranch string `json:"baseBranch,omitempty"`

	// valuesPath is the default Helm values file to patch, relative to the repo root.
	// A workload can override it with the annotation neuroops.io/values-path.
	// +optional
	ValuesPath string `json:"valuesPath,omitempty"`

	// tokenSecretRef points to the Secret, in the operator namespace, that holds
	// the GitHub token.
	// +required
	TokenSecretRef SecretKeyRef `json:"tokenSecretRef"`
}

// SecretKeyRef selects one key of a Secret in the operator namespace.
type SecretKeyRef struct {
	// name of the Secret.
	// +kubebuilder:validation:MinLength=1
	// +required
	Name string `json:"name"`

	// key inside the Secret.
	// +kubebuilder:default=token
	// +optional
	Key string `json:"key,omitempty"`
}

// LastRemediation records the most recent action taken under this policy.
type LastRemediation struct {
	// time of the action.
	Time metav1.Time `json:"time"`
	// remediator that produced the fix, e.g. oomkill.
	Remediator string `json:"remediator"`
	// workload that was fixed, as namespace/kind/name.
	Workload string `json:"workload"`
	// result of the action: reported, pr-opened, applied, skipped or failed.
	Result string `json:"result"`
	// message is a short human-readable summary.
	// +optional
	Message string `json:"message,omitempty"`
	// pullRequestURL is set when a pull request was opened.
	// +optional
	PullRequestURL string `json:"pullRequestURL,omitempty"`
}

// RemediationPolicyStatus defines the observed state of RemediationPolicy.
type RemediationPolicyStatus struct {
	// observedGeneration is the spec generation the controller last processed.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// lastRemediation is the most recent action taken under this policy.
	// +optional
	LastRemediation *LastRemediation `json:"lastRemediation,omitempty"`

	// conditions represent the current state of the policy.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=rp
// +kubebuilder:printcolumn:name="Mode",type=string,JSONPath=`.spec.mode`
// +kubebuilder:printcolumn:name="Last result",type=string,JSONPath=`.status.lastRemediation.result`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// RemediationPolicy tells NeuroOps which failures to fix, in which namespaces,
// within which limits, and whether to report, open a pull request or apply.
// It is cluster-scoped because one policy can cover many namespaces.
type RemediationPolicy struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of RemediationPolicy
	// +required
	Spec RemediationPolicySpec `json:"spec"`

	// status defines the observed state of RemediationPolicy
	// +optional
	Status RemediationPolicyStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// RemediationPolicyList contains a list of RemediationPolicy
type RemediationPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []RemediationPolicy `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &RemediationPolicy{}, &RemediationPolicyList{})
		return nil
	})
}

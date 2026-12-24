// Package remediator defines the plugin contract every NeuroOps remediator
// implements, and the registry the controller uses to run them.
//
// A remediator only decides. It looks at an object (Detect) and, if something
// is wrong, proposes a fix within the limits of a policy (Plan). It never
// changes the cluster or Git itself: the policy mode (dry-run, pr, auto)
// decides what happens with the plan. This keeps remediators small, pure and
// easy to test, and makes adding one as simple as adding a file.
package remediator

import (
	"context"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
)

// Remediator detects one kind of failure and plans its fix.
type Remediator interface {
	// Name is a short, stable identifier, e.g. "oomkill". It is used in
	// policies, metrics, logs and pull request branch names.
	Name() string

	// Detect inspects an object and returns a Finding when it shows the
	// failure this remediator handles, or nil when it does not.
	Detect(ctx context.Context, obj client.Object) (*Finding, error)

	// Plan turns a Finding into a proposed change, respecting the policy.
	// When the policy forbids the fix (for example above a cap), Plan returns
	// a Plan with Refused set and a reason, not an error.
	Plan(ctx context.Context, f *Finding, policy *remediationv1alpha1.RemediationPolicySpec) (*Plan, error)
}

// Workload identifies the object that owns the failing pod.
type Workload struct {
	Namespace string
	Kind      string // e.g. Deployment
	Name      string
}

// String returns namespace/kind/name, the format used in status and events.
func (w Workload) String() string {
	return w.Namespace + "/" + w.Kind + "/" + w.Name
}

// Finding is what a remediator saw.
type Finding struct {
	// Remediator is the Name() of the remediator that produced the finding.
	Remediator string
	// Workload is the owner to fix (not the pod, which is replaced on rollout).
	Workload Workload
	// Container is the failing container, when relevant.
	Container string
	// Reason is the Kubernetes reason, e.g. OOMKilled or CrashLoopBackOff.
	Reason string
	// Evidence holds the facts behind the finding, shown in events and PRs,
	// e.g. {"memoryLimit": "256Mi", "restarts": "3"}.
	Evidence map[string]string
	// DetectedAt is when the failure was observed.
	DetectedAt time.Time
}

// Change is one edit to the workload's configuration.
type Change struct {
	// Path locates the value, e.g. resources.limits.memory.
	Path string
	// From is the current value ("" when unset).
	From string
	// To is the proposed value.
	To string
}

// Plan is a proposed fix, or a refusal with its reason.
type Plan struct {
	Finding *Finding
	// Summary is one line, used as event message and PR title.
	Summary string
	// Explanation is a few sentences for humans: what broke, why this fix,
	// how to revert. Used in the PR body.
	Explanation string
	// Changes are the edits to apply. Empty when Refused.
	Changes []Change
	// Refused is true when the policy does not allow a fix.
	Refused bool
	// RefusedReason explains a refusal, e.g. "would exceed maxMemory 2Gi".
	RefusedReason string
	// ReportOnly marks a diagnosis: there is nothing to change in Git, so the
	// plan is reported (event, Slack) in every mode, never opened as a PR.
	ReportOnly bool
	// Advice is the AI advisor's diagnosis and steps, in Markdown. Empty when
	// AI is off or did not answer.
	Advice string
	// AIProposed is true when the changes come from the AI advisor, not from a
	// rule. The pull request says so.
	AIProposed bool
}

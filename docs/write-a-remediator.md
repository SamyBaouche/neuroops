# Write your first remediator

A remediator is a small Go package that recognizes **one** failure and says what to do about it.
You need about 30 minutes, basic Go, and no AWS account.

In this guide, you add one for **pods that cannot be scheduled**: no node has enough memory, or none
matches the pod's rules. The pod stays `Pending` and the application never starts.

First, check that your setup works: `make test` ([CONTRIBUTING.md](../CONTRIBUTING.md)).
The finished code is in [examples/unschedulable](../examples/unschedulable), tested by CI, if you get stuck.

## How it works

```text
a pod changes -> Detect(pod) -> Finding -> Plan(finding, policy) -> Plan -> guardrails -> event, Slack or pull request
                 your code                 your code
```

You write two functions. The controller does the rest: duplicates, policy, limits, events, pull
requests, metrics and the AI explanation.

| Function | Question | Rule |
| --- | --- | --- |
| `Detect` | Is this pod failing in my way? | Return `nil` when it is not. Be strict |
| `Plan` | What should change? | A change, a refusal with a reason, or a diagnosis |

Neither may write to the cluster or to Git.

## 1. The code

Create `pkg/remediators/unschedulable/unschedulable.go`:

```go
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
```

What to notice:

- **`Workload` is the Deployment, not the pod.** Pods are replaced, and the fix goes to their owner.
- **`Evidence` holds facts**, copied from Kubernetes. It is shown to humans, and to the AI advisor.
- **`ReportOnly: true`** means there is nothing safe to change. A good diagnosis is already useful.

## 2. The test

Every remediator uses the same test table. Create `pkg/remediators/unschedulable/unschedulable_test.go`:

```go
package unschedulable

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/SamyBaouche/neuroops/pkg/remediator/remediatortest"
)

func pod(status corev1.ConditionStatus) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "shop", Name: "api-abc-1", Labels: map[string]string{"pod-template-hash": "abc"},
			OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "api-abc"}},
		},
		Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{
			Type: corev1.PodScheduled, Status: status, Reason: corev1.PodReasonUnschedulable,
			Message: "0/2 nodes are available: 2 Insufficient memory.",
		}}},
	}
}

func TestUnschedulable(t *testing.T) {
	bare := pod(corev1.ConditionFalse)
	bare.OwnerReferences = nil

	remediatortest.Run(t, New(), []remediatortest.Case{
		{
			Name: "no node has enough memory", Object: pod(corev1.ConditionFalse),
			WantFinding: true, WantReportOnly: true, WantSummary: "2 Insufficient memory",
		},
		{Name: "scheduled pod", Object: pod(corev1.ConditionTrue)},
		{Name: "pod without a Deployment", Object: bare},
	})
}
```

```bash
go test ./pkg/remediators/unschedulable/
```

Always test what you must **not** detect. A false alarm costs more trust than a missed failure.

## 3. Register it

In `cmd/main.go`, import the package and add it to the list:

```go
registry.MustRegister(
	// ...
	containerconfig.New(),
	unschedulable.New(),
)
```

## 4. See it on a real cluster

```bash
make kind-up helm-kind
kubectl create namespace demo && kubectl label namespace demo neuroops.io/enabled=true
kubectl create deployment big -n demo --image=nginx
kubectl set resources deployment big -n demo --requests=memory=500Gi
kubectl get events -n demo | grep NeuroOps
```

## 5. Finish

- [ ] A page in [docs/runbooks](runbooks/README.md): confirm, mitigate, verify, follow up
- [ ] `make lint test`
- [ ] A pull request with the event you saw in step 4

## Go further: propose a change

When a safe fix exists, return it in `Changes` instead of `ReportOnly`:

```go
Changes: []remediator.Change{{
	Path: "containers[api].resources.limits.memory", From: "128Mi", To: "192Mi",
}},
```

In `pr` mode, this becomes a pull request on the Helm values. Three rules:

1. **Respect the policy.** Above a cap, return `Refused: true` and a `RefusedReason`.
2. **Explain the fix** in `Explanation`: what broke, why this change, how to go back.
3. **Never guess.** If two fixes are possible, diagnose.

Examples to read, from the simplest to the most complete:
[containerconfig](../pkg/remediators/containerconfig/containerconfig.go) (diagnosis),
[oomkill](../pkg/remediators/oomkill/oomkill.go) (one change and a cap),
[rollout](../pkg/remediators/rollout/rollout.go) (compares two revisions).

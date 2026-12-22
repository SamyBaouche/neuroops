package controller

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
)

// Guardrail defaults, used when a policy was created before the field existed.
const (
	defaultMaxPullRequestsPerHour = 3
	defaultMaxReplicas            = 10
)

var defaultMaxMemory = resource.MustParse("4Gi")

// protectedNamespace is true for namespaces NeuroOps never touches, whatever
// the policies say: the control plane's and its own.
func protectedNamespace(namespace, operatorNamespace string) bool {
	return strings.HasPrefix(namespace, "kube-") || (operatorNamespace != "" && namespace == operatorNamespace)
}

// excludedByPolicy is true when the policy lists the namespace in
// guardrails.excludedNamespaces.
func excludedByPolicy(spec *remediationv1alpha1.RemediationPolicySpec, namespace string) bool {
	return spec.Guardrails != nil && slices.Contains(spec.Guardrails.ExcludedNamespaces, namespace)
}

// effectiveMode turns auto into dry-run unless the policy allows it. The CRD
// already rejects that combination; this is defense in depth.
func effectiveMode(spec *remediationv1alpha1.RemediationPolicySpec) remediationv1alpha1.Mode {
	if spec.Mode == remediationv1alpha1.ModeAuto && (spec.Guardrails == nil || !spec.Guardrails.AllowAuto) {
		return remediationv1alpha1.ModeDryRun
	}
	if spec.Mode == "" {
		return remediationv1alpha1.ModeDryRun
	}
	return spec.Mode
}

// enforceCaps refuses a plan that proposes a memory value above maxMemory or a
// replica count above maxReplicas, whatever remediator produced it.
func enforceCaps(plan *remediator.Plan, spec *remediationv1alpha1.RemediationPolicySpec) *remediator.Plan {
	if plan.Refused || plan.ReportOnly {
		return plan
	}
	maxMemory, maxReplicas := defaultMaxMemory, int64(defaultMaxReplicas)
	if g := spec.Guardrails; g != nil {
		if g.MaxMemory != nil {
			maxMemory = *g.MaxMemory
		}
		if g.MaxReplicas != nil {
			maxReplicas = int64(*g.MaxReplicas)
		}
	}
	refuse := func(format string, args ...any) *remediator.Plan {
		return &remediator.Plan{Finding: plan.Finding, Refused: true,
			RefusedReason: "guardrail: " + fmt.Sprintf(format, args...)}
	}
	for _, c := range plan.Changes {
		switch {
		case strings.HasSuffix(c.Path, ".memory"):
			q, err := resource.ParseQuantity(c.To)
			if err != nil {
				return refuse("%s=%q is not a valid quantity", c.Path, c.To)
			}
			if q.Cmp(maxMemory) > 0 {
				return refuse("%s=%s is above maxMemory %s", c.Path, c.To, maxMemory.String())
			}
		case c.Path == "replicas" || strings.HasSuffix(c.Path, ".replicas"):
			n, err := strconv.ParseInt(c.To, 10, 32)
			if err != nil {
				return refuse("%s=%q is not a number", c.Path, c.To)
			}
			if n > maxReplicas {
				return refuse("%s=%d is above maxReplicas %d", c.Path, n, maxReplicas)
			}
		}
	}
	return plan
}

func maxPullRequestsPerHour(spec *remediationv1alpha1.RemediationPolicySpec) int {
	if spec.Guardrails != nil && spec.Guardrails.MaxPullRequestsPerHour != nil {
		return int(*spec.Guardrails.MaxPullRequestsPerHour)
	}
	return defaultMaxPullRequestsPerHour
}

// rateLimiter allows at most max events per key in any rolling window.
type rateLimiter struct {
	mu     sync.Mutex
	window time.Duration
	now    func() time.Time
	events map[string][]time.Time
}

func newRateLimiter(window time.Duration) *rateLimiter {
	return &rateLimiter{window: window, now: time.Now, events: map[string][]time.Time{}}
}

// allow records an event for key and returns true when fewer than max events
// happened in the window. A refused event is not recorded.
func (l *rateLimiter) allow(key string, maxEvents int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	recent := l.events[key][:0]
	for _, t := range l.events[key] {
		if now.Sub(t) < l.window {
			recent = append(recent, t)
		}
	}
	if len(recent) >= maxEvents {
		l.events[key] = recent
		return false
	}
	l.events[key] = append(recent, now)
	return true
}

package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
)

// Policy is the summary of a RemediationPolicy shown by "policies".
type Policy struct {
	Name            string    `json:"name"`
	Mode            string    `json:"mode"`
	Namespaces      string    `json:"namespaces"`
	LastResult      string    `json:"lastResult,omitempty"`
	LastWorkload    string    `json:"lastWorkload,omitempty"`
	LastTime        time.Time `json:"lastTime,omitzero"`
	LastPullRequest string    `json:"lastPullRequest,omitempty"`
}

// LoadPolicies lists the RemediationPolicies (cluster-scoped), sorted by name.
func LoadPolicies(ctx context.Context, c client.Reader) ([]Policy, error) {
	var list remediationv1alpha1.RemediationPolicyList
	if err := c.List(ctx, &list); err != nil {
		return nil, fmt.Errorf("listing RemediationPolicies (is NeuroOps installed?): %w", err)
	}
	out := make([]Policy, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, policyOf(&list.Items[i]))
	}
	slices.SortFunc(out, func(a, b Policy) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func policyOf(p *remediationv1alpha1.RemediationPolicy) Policy {
	mode := string(p.Spec.Mode)
	if mode == "" {
		mode = string(remediationv1alpha1.ModeDryRun)
	}
	namespaces := "all labelled"
	if p.Spec.NamespaceSelector != nil {
		namespaces = metav1.FormatLabelSelector(p.Spec.NamespaceSelector)
	}
	out := Policy{Name: p.Name, Mode: mode, Namespaces: namespaces}
	if last := p.Status.LastRemediation; last != nil {
		out.LastResult, out.LastWorkload = last.Result, last.Workload
		out.LastTime, out.LastPullRequest = last.Time.Time, last.PullRequestURL
	}
	return out
}

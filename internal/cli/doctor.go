package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
)

// Check is one line of the doctor's report.
type Check struct {
	Name   string `json:"name"`
	Result string `json:"result"` // ok, warning or failed
	Detail string `json:"detail"`
	Hint   string `json:"hint,omitempty"`
}

const (
	nameOperator = "Operator"
	namePolicies = "Policies"

	checkOK      = "ok"
	checkWarning = "warning"
	checkFailed  = "failed"
)

// Doctor checks that NeuroOps is installed and ready to act. It only reads.
func Doctor(ctx context.Context, c client.Reader) []Check {
	var namespaces corev1.NamespaceList
	if err := c.List(ctx, &namespaces); err != nil {
		return []Check{{"Cluster", checkFailed, err.Error(), "Check your kubeconfig and your network."}}
	}
	checks := []Check{{Name: "Cluster", Result: checkOK, Detail: fmt.Sprintf("%d namespaces", len(namespaces.Items))}}

	var policies remediationv1alpha1.RemediationPolicyList
	if err := c.List(ctx, &policies); err != nil {
		return append(checks, Check{"CRDs", checkFailed, "RemediationPolicy is not installed",
			"Install the chart: helm install neuroops oci://ghcr.io/samybaouche/charts/neuroops -n neuroops-system --create-namespace"})
	}
	checks = append(checks, Check{Name: "CRDs", Result: checkOK, Detail: "RemediationPolicy is installed"})

	operator, check := operatorCheck(ctx, c)
	checks = append(checks, check, policyCheck(policies.Items), namespaceCheck(policies.Items, namespaces.Items))
	if operator != nil {
		checks = append(checks, aiCheck(operator))
	}
	return checks
}

func operatorCheck(ctx context.Context, c client.Reader) (*appsv1.Deployment, Check) {
	var list appsv1.DeploymentList
	operator := client.MatchingLabels{"app.kubernetes.io/name": "neuroops", "control-plane": "controller-manager"}
	if err := c.List(ctx, &list, operator); err != nil {
		return nil, Check{nameOperator, checkFailed, err.Error(), ""}
	}
	if len(list.Items) == 0 {
		return nil, Check{nameOperator, checkFailed, "not found", "Install the chart, or wait for Argo CD."}
	}
	d := &list.Items[0]
	where := d.Namespace + "/" + d.Name
	if d.Status.AvailableReplicas == 0 {
		return d, Check{nameOperator, checkFailed, where + " is not available",
			"kubectl logs -n " + d.Namespace + " deploy/" + d.Name}
	}
	image := d.Spec.Template.Spec.Containers[0].Image
	return d, Check{Name: nameOperator, Result: checkOK, Detail: where + ", " + image[strings.LastIndex(image, "/")+1:]}
}

func policyCheck(policies []remediationv1alpha1.RemediationPolicy) Check {
	if len(policies) == 0 {
		return Check{namePolicies, checkFailed, "no RemediationPolicy", "Create one: NeuroOps does nothing without it."}
	}
	names := make([]string, 0, len(policies))
	for i := range policies {
		p := &policies[i]
		if p.Spec.Mode == remediationv1alpha1.ModePR && p.Spec.GitOps == nil {
			return Check{namePolicies, checkFailed, p.Name + " is in pr mode without spec.gitops",
				"Set the repository and the token Secret, or use dry-run."}
		}
		names = append(names, p.Name+" ("+policyOf(p).Mode+")")
	}
	return Check{Name: namePolicies, Result: checkOK, Detail: strings.Join(names, ", ")}
}

func namespaceCheck(policies []remediationv1alpha1.RemediationPolicy, namespaces []corev1.Namespace) Check {
	var watched []string
	for i := range namespaces {
		ns := &namespaces[i]
		if strings.HasPrefix(ns.Name, "kube-") {
			continue
		}
		for j := range policies {
			if selected(policies[j].Spec.NamespaceSelector, ns.Labels) {
				watched = append(watched, ns.Name)
				break
			}
		}
	}
	if len(watched) == 0 {
		return Check{"Namespaces", checkWarning, "no namespace matches a policy",
			"kubectl label namespace <name> neuroops.io/enabled=true"}
	}
	return Check{Name: "Namespaces", Result: checkOK, Detail: "watching " + strings.Join(watched, ", ")}
}

func selected(selector *metav1.LabelSelector, set map[string]string) bool {
	if selector == nil {
		return true
	}
	s, err := metav1.LabelSelectorAsSelector(selector)
	return err == nil && s.Matches(labels.Set(set))
}

func aiCheck(d *appsv1.Deployment) Check {
	for _, e := range d.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "NEUROOPS_AI_PROVIDER" && e.Value != "" {
			return Check{Name: "AI advisor", Result: checkOK, Detail: "on, " + e.Value}
		}
	}
	return Check{"AI advisor", checkWarning, "off", "Optional. Helm value ai.enabled=true"}
}

// WriteChecks prints the report. It returns an error when a check failed.
func WriteChecks(w io.Writer, th Theme, checks []Check, format string) error {
	if format == FormatJSON {
		if err := writeJSON(w, checks); err != nil {
			return err
		}
	}
	failed := 0
	for _, c := range checks {
		mark := th.green("✔")
		switch c.Result {
		case checkWarning:
			mark = th.yellow("!")
		case checkFailed:
			mark = th.red("✖")
			failed++
		}
		if format == FormatJSON {
			continue
		}
		_, _ = fmt.Fprintf(w, "%s %s %s\n", mark, th.bold(pad(c.Name, 12)), c.Detail)
		if c.Hint != "" {
			_, _ = fmt.Fprintln(w, "  "+pad("", 12)+" "+th.dim("→ "+c.Hint))
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d checks failed", failed)
	}
	return nil
}

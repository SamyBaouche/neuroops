package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/ai"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
	"github.com/SamyBaouche/neuroops/pkg/remediators/oomkill"
)

const (
	// ReasonAdvice is the event that carries the AI diagnosis, read by
	// kubectl neuroops explain.
	ReasonAdvice = "NeuroOpsAdvice"

	labelAIProposed = "ai-proposed"

	// minConfidence is what the model must claim before its change becomes a
	// plan. Below it, the diagnosis is still reported.
	minConfidence = 0.7

	// maxAdviceEvent leaves room for the prefix and suffix in the 1024 bytes of
	// an event message.
	maxAdviceEvent = 850
)

// Advisor explains an incident. *ai.Advisor implements it.
type Advisor interface {
	Advise(ctx context.Context, in ai.Incident) (*ai.Advice, error)
}

// LogReader reads the last lines of a container's log.
type LogReader interface {
	Logs(ctx context.Context, namespace, pod, container string, previous bool) (string, error)
}

// PodLogs reads logs from the Kubernetes API.
type PodLogs struct{ Client kubernetes.Interface }

// Logs implements LogReader: the last 80 lines, 32 KiB at most.
func (p PodLogs) Logs(ctx context.Context, namespace, pod, container string, previous bool) (string, error) {
	raw, err := p.Client.CoreV1().Pods(namespace).GetLogs(pod, &corev1.PodLogOptions{
		Container: container, Previous: previous, TailLines: new(int64(80)), LimitBytes: new(int64(32 << 10)),
	}).DoRaw(ctx)
	return string(raw), err
}

// advise adds the AI diagnosis to a plan. When no rule could fix the failure,
// it may also turn the plan into the change the model proposes: that change
// goes through the policy guardrails and the pull request like any other.
//
// The AI is optional at every step: off, over budget, slow or wrong, the
// original plan is reported unchanged. The error is only there to tell a model
// that is starting, or failing, from one that has nothing to add.
func (r *PodWatcher) advise(
	ctx context.Context, policy *remediationv1alpha1.RemediationPolicy, pod *corev1.Pod, plan *remediator.Plan,
) (*remediator.Plan, error) {
	if r.Advisor == nil || strings.Contains(plan.RefusedReason, "disabled by the policy") {
		return plan, nil
	}
	log := logf.FromContext(ctx)
	f := plan.Finding

	start := time.Now()
	advice, err := r.Advisor.Advise(ctx, r.incidentContext(ctx, r.failingPod(ctx, pod, f), plan))
	if errors.Is(err, ai.ErrBudget) {
		aiRequestsTotal.WithLabelValues("budget").Inc()
		log.Info("Skipped the AI advisor: monthly budget reached", "workload", f.Workload.String())
		return plan, err
	}
	if errors.Is(err, ai.ErrModelStarting) {
		aiRequestsTotal.WithLabelValues("starting").Inc()
		log.Info("The AI model is not running yet", "workload", f.Workload.String(), "detail", err.Error())
		return plan, err
	}
	aiDurationSeconds.Observe(time.Since(start).Seconds())
	if err != nil {
		aiRequestsTotal.WithLabelValues("error").Inc()
		log.Error(err, "AI advisor failed, reporting without it", "workload", f.Workload.String())
		return plan, err
	}
	aiRequestsTotal.WithLabelValues("ok").Inc()
	aiTokensTotal.WithLabelValues("input").Add(float64(advice.Usage.InputTokens))
	aiTokensTotal.WithLabelValues("output").Add(float64(advice.Usage.OutputTokens))
	aiCostUSD.Add(advice.CostUSD)
	aiChangesTotal.WithLabelValues("allowed").Add(float64(len(advice.Changes)))
	aiChangesTotal.WithLabelValues("refused").Add(float64(len(advice.Dropped)))
	log.Info("AI advisor answered", "workload", f.Workload.String(), "category", advice.Category,
		"confidence", advice.Confidence, "costUSD", advice.CostUSD, "droppedChanges", advice.Dropped)

	target, _ := r.workload(ctx, pod, f.Workload)
	r.Recorder.Eventf(target, corev1.EventTypeNormal, ReasonAdvice, "[%s] %s (policy %s, mode %s)",
		f.Remediator, adviceEvent(advice), policy.Name, effectiveMode(&policy.Spec))

	return applyAdvice(plan, advice, &policy.Spec), nil
}

// aiMayDecide returns true when the AI may turn this plan into a change. A rule
// that has a fix, or a guardrail that refused one, has the last word. OOMKill
// refusals are about its own memory cap: the AI must not go around it.
func aiMayDecide(plan *remediator.Plan) bool {
	return (plan.ReportOnly || plan.Refused) && !strings.HasPrefix(plan.RefusedReason, "guardrail:") &&
		plan.Finding.Remediator != oomkill.Name
}

// applyAdvice merges the advice into a copy of the plan.
func applyAdvice(
	plan *remediator.Plan, advice *ai.Advice, spec *remediationv1alpha1.RemediationPolicySpec,
) *remediator.Plan {
	out := *plan
	out.Advice = adviceMarkdown(advice)

	if !aiMayDecide(plan) {
		return &out
	}
	name := plan.Finding.Workload.Name
	if len(advice.Changes) == 0 || advice.Confidence < minConfidence {
		out.Refused, out.RefusedReason, out.ReportOnly = false, "", true
		out.Summary = fmt.Sprintf("%s: %s", name, advice.RootCause)
		return &out
	}

	out.Refused, out.RefusedReason, out.ReportOnly, out.AIProposed = false, "", false, true
	out.Changes = make([]remediator.Change, 0, len(advice.Changes))
	keys := make([]string, 0, len(advice.Changes))
	for _, c := range advice.Changes {
		out.Changes = append(out.Changes, remediator.Change{
			Path: "containers[" + plan.Finding.Container + "]." + c.Key, From: c.From, To: c.To,
		})
		keys = append(keys, fmt.Sprintf("%s to %s", c.Key, c.To))
	}
	out.Summary = fmt.Sprintf("AI-proposed fix for %s: set %s", name, strings.Join(keys, ", "))
	out.Explanation = fmt.Sprintf("Deployment `%s/%s` failed with %s, and no rule covers it.",
		plan.Finding.Workload.Namespace, name, plan.Finding.Reason)
	checked := enforceCaps(&out, spec)
	checked.Advice = out.Advice
	return checked
}

// adviceEvent is the advice on one line. " || " separates the steps for
// kubectl neuroops explain.
func adviceEvent(a *ai.Advice) string {
	s := fmt.Sprintf("Cause (%.0f%% confident): %s", a.Confidence*100, a.RootCause)
	for _, step := range a.Steps {
		s += " || " + step
	}
	if len(s) > maxAdviceEvent {
		s = strings.ToValidUTF8(s[:maxAdviceEvent], "") + "..."
	}
	return s
}

func adviceMarkdown(a *ai.Advice) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**AI advisor** (%s, %.0f%% confident)\n%s\n", strings.ReplaceAll(a.Category, "_", " "),
		a.Confidence*100, a.RootCause)
	if len(a.Evidence) > 0 {
		b.WriteString("\nEvidence:\n")
		for _, e := range a.Evidence {
			b.WriteString("- " + e + "\n")
		}
	}
	if len(a.Steps) > 0 {
		b.WriteString("\nHow to fix it for good:\n")
		for i, s := range a.Steps {
			fmt.Fprintf(&b, "%d. %s\n", i+1, s)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

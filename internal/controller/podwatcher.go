package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/audit"
	"github.com/SamyBaouche/neuroops/pkg/gitops"
	"github.com/SamyBaouche/neuroops/pkg/notify"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
	"github.com/SamyBaouche/neuroops/pkg/remediators/rollout"
	"github.com/SamyBaouche/neuroops/pkg/reports"
)

// EventRecorder is the part of record.EventRecorder NeuroOps uses.
type EventRecorder interface {
	Eventf(object runtime.Object, eventtype, reason, messageFmt string, args ...any)
}

// Event reasons, visible in `kubectl get events` and `kubectl describe`.
const (
	ReasonRemediationPlanned = "NeuroOpsRemediationPlanned"
	ReasonRemediationRefused = "NeuroOpsRemediationRefused"
	ReasonPullRequestOpened  = "NeuroOpsPullRequestOpened"
	ReasonPullRequestFailed  = "NeuroOpsPullRequestFailed"
	ReasonDiagnosis          = "NeuroOpsDiagnosis"

	// AnnotationValuesPath on a Deployment names the Helm values file to
	// patch in the GitOps repository. It overrides spec.gitops.valuesPath.
	AnnotationValuesPath = "neuroops.io/values-path"
	// AnnotationValuesPrefix is the values key that holds the container's
	// settings when the chart nests them (e.g. api for api.resources...).
	AnnotationValuesPrefix = "neuroops.io/values-prefix"

	// incidentTTL is how long the same incident is not reported again.
	incidentTTL = 10 * time.Minute
	// revisionAnnotation is the rollout number the Deployment controller writes.
	revisionAnnotation = "deployment.kubernetes.io/revision"
)

// PodWatcher is the detection loop. On every pod change it asks each
// remediator whether it sees a failure, finds the RemediationPolicy that
// covers the namespace, plans the fix and reports it.
//
// In dry-run the plan becomes a Kubernetes event on the workload and an
// optional Slack message; in pr mode it becomes a pull request on the GitOps
// repository. auto mode comes later.
type PodWatcher struct {
	client.Client
	Scheme   *runtime.Scheme
	Registry *remediator.Registry
	Recorder EventRecorder
	// Notifier is optional (nil disables Slack).
	Notifier notify.Notifier
	// Opener opens pull requests in pr mode.
	Opener gitops.Opener
	// SecretReader reads the GitHub token Secret. Use the manager's API
	// reader so Secrets are not cached cluster-wide.
	SecretReader client.Reader
	// Namespace is where the operator runs and where its Secrets live.
	Namespace string
	// Audit records every decision as a JSON line. Nil disables it.
	Audit *audit.Logger
	// Incidents is shared with the RecoveryWatcher to measure MTTR. Nil
	// disables MTTR.
	Incidents *IncidentTracker
	// Reports keeps one JSON report per incident, outside the cluster. Nil disables it.
	Reports ReportStore
	// MemoryUSDPerGiBHour prices memory changes in pull requests. 0: no price.
	MemoryUSDPerGiBHour float64
	// Advisor explains incidents with AI. Nil turns it off.
	Advisor Advisor
	// Logs reads the failing container's last lines for the Advisor. Nil: no logs.
	Logs LogReader
	// ModelColdStart is how long an incident waits for a self-hosted model that
	// is off or starting. 0: it is reported without the AI.
	ModelColdStart time.Duration

	seen  *dedupe
	prMax *rateLimiter
	cold  *coldStarts
}

// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=events,verbs=list;create;patch
// +kubebuilder:rbac:groups="",resources=pods/log,verbs=get
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch
// +kubebuilder:rbac:groups=remediation.neuroops.io,resources=remediationpolicies,verbs=get;list;watch
// +kubebuilder:rbac:groups=remediation.neuroops.io,resources=remediationpolicies/status,verbs=get;update;patch
// +kubebuilder:rbac:groups="",namespace=neuroops-system,resources=secrets,verbs=get

// Reconcile runs every remediator against the pod.
func (r *PodWatcher) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if protectedNamespace(req.Namespace, r.Namespace) {
		return ctrl.Result{}, nil
	}
	log := logf.FromContext(ctx)

	var pod corev1.Pod
	if err := r.Get(ctx, req.NamespacedName, &pod); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	var result ctrl.Result
	for _, rem := range r.Registry.All() {
		finding, err := rem.Detect(ctx, &pod)
		if err != nil {
			return ctrl.Result{}, fmt.Errorf("%s detect: %w", rem.Name(), err)
		}
		if finding == nil {
			continue
		}
		policy, err := r.policyFor(ctx, pod.Namespace)
		if err != nil {
			return ctrl.Result{}, err
		}
		if policy == nil {
			log.V(1).Info("failure detected but no RemediationPolicy covers this namespace",
				"remediator", rem.Name(), "workload", finding.Workload.String(), "reason", finding.Reason)
			continue
		}
		if excludedByPolicy(&policy.Spec, pod.Namespace) {
			log.V(1).Info("failure detected in a namespace excluded by the policy guardrails",
				"remediator", rem.Name(), "namespace", pod.Namespace, "policy", policy.Name)
			continue
		}
		waiting, err := r.handle(ctx, policy, &pod, rem, finding)
		if err != nil {
			return ctrl.Result{}, err
		}
		if waiting {
			result.RequeueAfter = coldStartRetry
		}
	}
	return result, nil
}

// handle plans, explains and reports one finding, once. It returns true while
// the incident waits for a self-hosted model to start: it was reported without
// the AI, and is reported again when the diagnosis is there.
func (r *PodWatcher) handle(
	ctx context.Context, policy *remediationv1alpha1.RemediationPolicy, pod *corev1.Pod,
	rem remediator.Remediator, finding *remediator.Finding,
) (bool, error) {
	// The revision is part of the key: a new version that fails right after a
	// fix is a new incident, a pod that keeps failing is not.
	key := rem.Name() + "/" + finding.Workload.String() + "/" + finding.Container
	if _, d := r.workload(ctx, pod, finding.Workload); d != nil {
		key += "/" + d.Annotations[revisionAnnotation]
	}
	waited := r.coldStarts().waiting(key)
	if !waited {
		if !r.dedupe().firstSeen(key) {
			return false, nil
		}
		findingsTotal.WithLabelValues(rem.Name()).Inc()
		r.Incidents.Open(finding.Workload.String(), rem.Name(), detectedAt(finding))
	}

	plan, err := rem.Plan(ctx, finding, &policy.Spec)
	if err != nil {
		return false, fmt.Errorf("%s plan: %w", rem.Name(), err)
	}
	plan = enforceCaps(plan, &policy.Spec)
	advised, err := r.advise(ctx, policy, pod, plan)

	// Only an incident no rule can fix is worth starting a GPU for.
	wait := errors.Is(err, ai.ErrModelStarting) && aiMayDecide(plan) && r.coldStarts().wait(key, r.ModelColdStart)
	if !wait {
		r.coldStarts().done(key)
	}
	if waited && err != nil {
		if !wait {
			logf.FromContext(ctx).Info("Stopped waiting for the AI model", "workload", finding.Workload.String())
		}
		return wait, nil
	}
	return wait, r.report(ctx, policy, pod, advised)
}

// outcome is what happened to a plan, reported as event, log, Slack and status.
type outcome struct {
	reason  string
	result  string // reported, diagnosed, refused, rate-limited, pr-opened, failed
	message string
	url     string
}

// report applies the policy mode to a plan: dry-run reports it, pr opens a
// pull request. auto is not implemented yet and reports as dry-run, so
// nothing is changed by surprise.
func (r *PodWatcher) report(
	ctx context.Context, policy *remediationv1alpha1.RemediationPolicy, pod *corev1.Pod, plan *remediator.Plan,
) error {
	log := logf.FromContext(ctx)
	f := plan.Finding
	mode := effectiveMode(&policy.Spec)
	target, deployment := r.workload(ctx, pod, f.Workload)
	if note := costNote(plan.Changes, deployment, r.MemoryUSDPerGiBHour); note != "" {
		priced := *plan
		priced.Explanation = strings.TrimSpace(plan.Explanation + "\n\n" + note)
		plan = &priced
	}

	// The rate limit is only checked, and counted, when a pull request would open.
	wantsPR := mode == remediationv1alpha1.ModePR && !plan.Refused && !plan.ReportOnly
	prLimit := maxPullRequestsPerHour(&policy.Spec)

	var out outcome
	switch {
	case plan.Refused:
		out = outcome{reason: ReasonRemediationRefused, result: "refused", message: plan.RefusedReason}
	case plan.ReportOnly:
		// A diagnosis has nothing to change in Git: report it in every mode.
		out = outcome{reason: ReasonDiagnosis, result: resultDiagnosed, message: plan.Summary}
	case wantsPR && !r.rateLimiter().allow(f.Workload.Namespace, prLimit):
		out = outcome{reason: ReasonRemediationRefused, result: "rate-limited", message: fmt.Sprintf(
			"guardrail: already %d pull requests in namespace %s in the last hour: %s",
			prLimit, f.Workload.Namespace, plan.Summary)}
	case wantsPR:
		out = r.openPullRequest(ctx, policy, deployment, plan)
	default:
		if mode != remediationv1alpha1.ModeDryRun {
			log.Info("mode not implemented yet, reporting as dry-run", "mode", mode, "policy", policy.Name)
		}
		out = outcome{reason: ReasonRemediationPlanned, result: "reported", message: plan.Summary}
	}

	remediationsTotal.WithLabelValues(f.Remediator, string(mode), out.result).Inc()
	if out.result == resultPROpened {
		detectToPRSeconds.WithLabelValues(f.Remediator).Observe(time.Since(detectedAt(f)).Seconds())
	}

	eventType := corev1.EventTypeWarning
	if out.result == resultPROpened {
		eventType = corev1.EventTypeNormal
	}
	r.Recorder.Eventf(target, eventType, out.reason, "[%s] %s (policy %s, mode %s)",
		f.Remediator, out.message, policy.Name, mode)
	log.Info("remediation decided", "result", out.result, "remediator", f.Remediator,
		"workload", f.Workload.String(), "container", f.Container, "reason", f.Reason,
		"policy", policy.Name, "mode", mode, "message", out.message)

	if r.Notifier != nil {
		text := fmt.Sprintf(":rotating_light: *%s* on `%s` (container `%s`)\n%s",
			f.Reason, f.Workload.String(), f.Container, out.message)
		if out.url != "" {
			text += "\nReview: " + out.url
		} else if (out.result == "reported" || out.result == resultDiagnosed) && plan.Explanation != "" {
			text += "\n\n" + plan.Explanation
		}
		if plan.Advice != "" {
			text += "\n\n" + plan.Advice
		}
		if err := r.Notifier.Notify(ctx, text); err != nil {
			// Slack being down must not block detection.
			log.Error(err, "slack notification failed")
		}
	}

	changes := make([]audit.Change, 0, len(plan.Changes))
	for _, c := range plan.Changes {
		changes = append(changes, audit.Change{Path: c.Path, From: c.From, To: c.To})
	}
	if err := r.Audit.Log(audit.Record{
		Policy: policy.Name, Mode: string(mode), Remediator: f.Remediator, Namespace: f.Workload.Namespace,
		Workload: f.Workload.String(), Container: f.Container, Reason: f.Reason, Result: out.result,
		Message: out.message, PullRequestURL: out.url, Changes: changes,
	}); err != nil {
		log.Error(err, "audit log failed")
	}
	r.store(ctx, policy.Name, string(mode), plan, out)

	return r.recordLastRemediation(ctx, policy, remediationv1alpha1.LastRemediation{
		Time:           metav1.NewTime(time.Now()),
		Remediator:     f.Remediator,
		Workload:       f.Workload.String(),
		Result:         out.result,
		Message:        out.message,
		PullRequestURL: out.url,
	})
}

// ReportStore keeps incident reports. *reports.S3 implements it.
type ReportStore interface {
	Put(ctx context.Context, r reports.Report) error
}

// store saves the incident report. Losing one must not block detection.
func (r *PodWatcher) store(ctx context.Context, policy, mode string, plan *remediator.Plan, out outcome) {
	if r.Reports == nil {
		return
	}
	f := plan.Finding
	changes := make([]reports.Change, 0, len(plan.Changes))
	for _, c := range plan.Changes {
		changes = append(changes, reports.Change{Path: c.Path, From: c.From, To: c.To})
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := r.Reports.Put(ctx, reports.Report{
		DetectedAt: detectedAt(f).UTC(), DecidedAt: time.Now().UTC(),
		Policy: policy, Mode: mode, Remediator: f.Remediator, Namespace: f.Workload.Namespace,
		Workload: f.Workload.String(), Container: f.Container, Reason: f.Reason, Evidence: f.Evidence,
		Result: out.result, Message: out.message, Changes: changes, Advice: plan.Advice,
		AIProposed: plan.AIProposed, PullRequestURL: out.url,
	}); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to store the incident report", "workload", f.Workload.String())
	}
}

// openPullRequest turns the plan into a pull request on the policy's GitOps
// repository. Failures are reported, not retried in a loop.
func (r *PodWatcher) openPullRequest(
	ctx context.Context, policy *remediationv1alpha1.RemediationPolicy, deployment *appsv1.Deployment,
	plan *remediator.Plan,
) outcome {
	fail := func(format string, args ...any) outcome {
		return outcome{reason: ReasonPullRequestFailed, result: "failed", message: fmt.Sprintf(format, args...)}
	}
	if r.Opener == nil || policy.Spec.GitOps == nil {
		return fail("pr mode needs spec.gitops and a configured opener")
	}
	g := policy.Spec.GitOps

	valuesPath, prefix := g.ValuesPath, ""
	if deployment != nil {
		if v := deployment.Annotations[AnnotationValuesPath]; v != "" {
			valuesPath = v
		}
		prefix = deployment.Annotations[AnnotationValuesPrefix]
	}
	if valuesPath == "" {
		return fail("no values file: set the %s annotation on the Deployment or spec.gitops.valuesPath",
			AnnotationValuesPath)
	}

	token, err := r.githubToken(ctx, g.TokenSecretRef)
	if err != nil {
		return fail("cannot read the GitHub token: %v", err)
	}

	edits := make([]gitops.Edit, 0, len(plan.Changes))
	for _, c := range plan.Changes {
		edits = append(edits, gitops.Edit{Key: valuesKey(c.Path, prefix), Value: c.To})
	}
	baseBranch := g.BaseBranch
	if baseBranch == "" {
		baseBranch = "main"
	}
	var prLabels []string
	if plan.AIProposed {
		prLabels = []string{labelAIProposed}
	}
	res, err := r.Opener.Open(ctx, gitops.Request{
		Repository: g.Repository,
		BaseBranch: baseBranch,
		Branch:     branchName(plan.Finding),
		Path:       valuesPath,
		Edits:      edits,
		Title:      plan.Summary,
		Body:       prBody(policy.Name, valuesPath, plan, edits),
		Token:      token,
		Labels:     prLabels,
	})
	if errors.Is(err, gitops.ErrNoChange) {
		return outcome{reason: ReasonDiagnosis, result: resultDiagnosed,
			message: "Already fixed in " + valuesPath + " on " + baseBranch + ", waiting for the GitOps controller to deploy it"}
	}
	if err != nil {
		return fail("could not open the pull request: %v", err)
	}
	msg := "Opened " + res.URL + ": " + plan.Summary
	if res.AlreadyOpen {
		msg = "Pull request already open: " + res.URL
	}
	return outcome{reason: ReasonPullRequestOpened, result: resultPROpened, message: msg, url: res.URL}
}

func (r *PodWatcher) githubToken(ctx context.Context, ref remediationv1alpha1.SecretKeyRef) (string, error) {
	if r.SecretReader == nil {
		return "", fmt.Errorf("no secret reader configured")
	}
	var secret corev1.Secret
	key := client.ObjectKey{Namespace: r.Namespace, Name: ref.Name}
	if err := r.SecretReader.Get(ctx, key, &secret); err != nil {
		return "", err
	}
	field := ref.Key
	if field == "" {
		field = "token"
	}
	token := strings.TrimSpace(string(secret.Data[field]))
	if token == "" {
		return "", fmt.Errorf("secret %s/%s has no key %q", r.Namespace, ref.Name, field)
	}
	return token, nil
}

// valuesKey maps a plan path such as containers[api].resources.limits.memory
// to the Helm values key: resources.limits.memory, under an optional prefix
// for charts that nest the container's values (e.g. api.resources...).
func valuesKey(path, prefix string) string {
	if strings.HasPrefix(path, "containers[") {
		if i := strings.Index(path, "]."); i >= 0 {
			path = path[i+2:]
		}
	}
	if prefix != "" {
		return prefix + "." + path
	}
	return path
}

// branchName is deterministic per incident, so a second OOMKill of the same
// container finds the pull request that is already open.
func branchName(f *remediator.Finding) string {
	raw := strings.Join([]string{f.Remediator, f.Workload.Namespace, f.Workload.Name, f.Container}, "-")
	var b strings.Builder
	for _, c := range strings.ToLower(raw) {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
			b.WriteRune(c)
		} else {
			b.WriteRune('-')
		}
	}
	return "neuroops/" + b.String()
}

func prBody(policy, valuesPath string, plan *remediator.Plan, edits []gitops.Edit) string {
	var b strings.Builder
	b.WriteString(plan.Explanation)
	if plan.Advice != "" {
		b.WriteString("\n\n" + plan.Advice)
	}
	if plan.AIProposed {
		b.WriteString("\n\n**This change was proposed by an AI model.** It passed the allowlist and the policy " +
			"guardrails, but check that it fixes the root cause before merging.")
	}
	b.WriteString("\n\n### Change\n\n| File | Key | From | To |\n| --- | --- | --- | --- |\n")
	for i, e := range edits {
		from := ""
		if i < len(plan.Changes) {
			from = plan.Changes[i].From
		}
		fmt.Fprintf(&b, "| `%s` | `%s` | %s | %s |\n", valuesPath, e.Key, from, e.Value)
	}
	if len(plan.Finding.Evidence) > 0 {
		b.WriteString("\n### Evidence\n\n")
		keys := make([]string, 0, len(plan.Finding.Evidence))
		for k := range plan.Finding.Evidence {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "- %s: %s\n", k, plan.Finding.Evidence[k])
		}
	}
	fmt.Fprintf(&b, "\n---\nOpened by NeuroOps (remediator `%s`, policy `%s`). "+
		"Review and merge: your GitOps controller deploys the change.\n", plan.Finding.Remediator, policy)
	return b.String()
}

// workload returns the object to attach events to (the Deployment, or the
// pod when the Deployment cannot be read) and the Deployment itself.
func (r *PodWatcher) workload(
	ctx context.Context, pod *corev1.Pod, w remediator.Workload,
) (runtime.Object, *appsv1.Deployment) {
	if w.Kind != "Deployment" {
		return pod, nil
	}
	var d appsv1.Deployment
	if err := r.Get(ctx, client.ObjectKey{Namespace: w.Namespace, Name: w.Name}, &d); err != nil {
		return pod, nil
	}
	return &d, &d
}

func (r *PodWatcher) recordLastRemediation(
	ctx context.Context, policy *remediationv1alpha1.RemediationPolicy, last remediationv1alpha1.LastRemediation,
) error {
	base := policy.DeepCopy()
	policy.Status.LastRemediation = &last
	policy.Status.ObservedGeneration = policy.Generation
	if err := r.Status().Patch(ctx, policy, client.MergeFrom(base)); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("update policy status: %w", err)
	}
	return nil
}

// policyFor returns the policy that covers a namespace, or nil. Policies are
// checked by name so the choice is stable when several match.
func (r *PodWatcher) policyFor(ctx context.Context, namespace string) (*remediationv1alpha1.RemediationPolicy, error) {
	var list remediationv1alpha1.RemediationPolicyList
	if err := r.List(ctx, &list); err != nil {
		return nil, fmt.Errorf("list policies: %w", err)
	}
	if len(list.Items) == 0 {
		return nil, nil
	}
	var ns corev1.Namespace
	if err := r.Get(ctx, client.ObjectKey{Name: namespace}, &ns); err != nil {
		return nil, fmt.Errorf("get namespace %s: %w", namespace, err)
	}
	slices.SortFunc(list.Items, func(a, b remediationv1alpha1.RemediationPolicy) int {
		return strings.Compare(a.Name, b.Name)
	})
	for i := range list.Items {
		ok, err := selects(list.Items[i].Spec.NamespaceSelector, ns.Labels)
		if err != nil {
			return nil, fmt.Errorf("policy %s: %w", list.Items[i].Name, err)
		}
		if ok {
			return &list.Items[i], nil
		}
	}
	return nil, nil
}

// selects reports whether a namespace selector matches namespace labels. A nil
// selector matches every namespace.
func selects(sel *metav1.LabelSelector, nsLabels map[string]string) (bool, error) {
	if sel == nil {
		return true, nil
	}
	s, err := metav1.LabelSelectorAsSelector(sel)
	if err != nil {
		return false, err
	}
	return s.Matches(labels.Set(nsLabels)), nil
}

// detectedAt is when the remediator saw the failure, or now if it did not say.
func detectedAt(f *remediator.Finding) time.Time {
	if f.DetectedAt.IsZero() {
		return time.Now()
	}
	return f.DetectedAt
}

func (r *PodWatcher) rateLimiter() *rateLimiter {
	if r.prMax == nil {
		r.prMax = newRateLimiter(time.Hour)
	}
	return r.prMax
}

func (r *PodWatcher) dedupe() *dedupe {
	if r.seen == nil {
		r.seen = newDedupe(incidentTTL)
	}
	return r.seen
}

func (r *PodWatcher) coldStarts() *coldStarts {
	if r.cold == nil {
		r.cold = newColdStarts()
	}
	return r.cold
}

// WaitingForModel returns how many incidents wait for the AI model to start.
func (r *PodWatcher) WaitingForModel() float64 { return r.coldStarts().count() }

// SetupWithManager registers the watcher with the manager.
func (r *PodWatcher) SetupWithManager(mgr ctrl.Manager) error {
	r.dedupe()
	r.rateLimiter()
	r.coldStarts()
	return ctrl.NewControllerManagedBy(mgr).
		For(&corev1.Pod{}).
		// A stuck rollout shows on the Deployment, not on its pods: requeue
		// the pods when a Deployment passes its progress deadline.
		Watches(&appsv1.Deployment{}, handler.EnqueueRequestsFromMapFunc(r.podsOfStuckDeployment)).
		Named("podwatcher").
		Complete(r)
}

// podsOfStuckDeployment maps a Deployment whose rollout is stuck to its pods,
// so the rollout remediator sees it. Other Deployments map to nothing.
func (r *PodWatcher) podsOfStuckDeployment(ctx context.Context, obj client.Object) []reconcile.Request {
	d, ok := obj.(*appsv1.Deployment)
	if !ok || protectedNamespace(d.Namespace, r.Namespace) {
		return nil
	}
	if stuck, _ := rollout.Stuck(d); !stuck || d.Spec.Selector == nil {
		return nil
	}
	sel, err := metav1.LabelSelectorAsSelector(d.Spec.Selector)
	if err != nil {
		return nil
	}
	var pods corev1.PodList
	inDeployment := client.MatchingLabelsSelector{Selector: sel}
	if err := r.List(ctx, &pods, client.InNamespace(d.Namespace), inDeployment); err != nil {
		logf.FromContext(ctx).Error(err, "list pods of a stuck deployment", "deployment", d.Name)
		return nil
	}
	reqs := make([]reconcile.Request, 0, len(pods.Items))
	for i := range pods.Items {
		reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&pods.Items[i])})
	}
	return reqs
}

// resultDiagnosed is the outcome when there is nothing to change.
const resultDiagnosed = "diagnosed"

// resultPROpened is the outcome when a pull request is open for the fix.
const resultPROpened = "pr-opened"

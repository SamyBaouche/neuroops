package controller

import (
	"context"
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
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/notify"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
)

// EventRecorder is the part of record.EventRecorder NeuroOps uses.
type EventRecorder interface {
	Eventf(object runtime.Object, eventtype, reason, messageFmt string, args ...any)
}

// Event reasons, visible in `kubectl get events` and `kubectl describe`.
const (
	ReasonRemediationPlanned = "NeuroOpsRemediationPlanned"
	ReasonRemediationRefused = "NeuroOpsRemediationRefused"

	// incidentTTL is how long the same incident is not reported again.
	incidentTTL = 10 * time.Minute
)

// PodWatcher is the detection loop. On every pod change it asks each
// remediator whether it sees a failure, finds the RemediationPolicy that
// covers the namespace, plans the fix and reports it.
//
// Only dry-run is implemented here: the plan becomes a Kubernetes event on
// the workload and an optional Slack message. pr and auto modes come next.
type PodWatcher struct {
	client.Client
	Scheme   *runtime.Scheme
	Registry *remediator.Registry
	Recorder EventRecorder
	// Notifier is optional (nil disables Slack).
	Notifier notify.Notifier

	seen *dedupe
}

// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch
// +kubebuilder:rbac:groups=remediation.neuroops.io,resources=remediationpolicies,verbs=get;list;watch
// +kubebuilder:rbac:groups=remediation.neuroops.io,resources=remediationpolicies/status,verbs=get;update;patch

// Reconcile runs every remediator against the pod.
func (r *PodWatcher) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if strings.HasPrefix(req.Namespace, "kube-") {
		return ctrl.Result{}, nil
	}
	log := logf.FromContext(ctx)

	var pod corev1.Pod
	if err := r.Get(ctx, req.NamespacedName, &pod); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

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
		key := rem.Name() + "/" + finding.Workload.String() + "/" + finding.Container
		if !r.dedupe().firstSeen(key) {
			continue
		}

		plan, err := rem.Plan(ctx, finding, &policy.Spec)
		if err != nil {
			return ctrl.Result{}, fmt.Errorf("%s plan: %w", rem.Name(), err)
		}
		if err := r.report(ctx, policy, &pod, plan); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{}, nil
}

// report applies the policy mode to a plan. Only dry-run exists for now; other
// modes fall back to a dry-run report so nothing is changed by surprise.
func (r *PodWatcher) report(
	ctx context.Context, policy *remediationv1alpha1.RemediationPolicy, pod *corev1.Pod, plan *remediator.Plan,
) error {
	log := logf.FromContext(ctx)
	f := plan.Finding
	mode := policy.Spec.Mode
	if mode != remediationv1alpha1.ModeDryRun {
		log.Info("mode not implemented yet, reporting as dry-run", "mode", mode, "policy", policy.Name)
	}

	target := r.eventTarget(ctx, pod, f.Workload)
	reason, result, message := ReasonRemediationPlanned, "reported", plan.Summary
	if plan.Refused {
		reason, result, message = ReasonRemediationRefused, "refused", plan.RefusedReason
	}
	r.Recorder.Eventf(target, corev1.EventTypeWarning, reason, "[%s] %s (policy %s, mode %s)",
		f.Remediator, message, policy.Name, mode)
	log.Info("remediation decided", "result", result, "remediator", f.Remediator, "workload", f.Workload.String(),
		"container", f.Container, "reason", f.Reason, "policy", policy.Name, "mode", mode, "message", message)

	if r.Notifier != nil {
		text := fmt.Sprintf(":rotating_light: *%s* on `%s` (container `%s`)\n%s",
			f.Reason, f.Workload.String(), f.Container, message)
		if !plan.Refused && plan.Explanation != "" {
			text += "\n\n" + plan.Explanation
		}
		if err := r.Notifier.Notify(ctx, text); err != nil {
			// Slack being down must not block detection.
			log.Error(err, "slack notification failed")
		}
	}

	return r.recordLastRemediation(ctx, policy, remediationv1alpha1.LastRemediation{
		Time:       metav1.NewTime(time.Now()),
		Remediator: f.Remediator,
		Workload:   f.Workload.String(),
		Result:     result,
		Message:    message,
	})
}

// eventTarget returns the Deployment to attach the event to, or the pod when
// the Deployment cannot be read.
func (r *PodWatcher) eventTarget(ctx context.Context, pod *corev1.Pod, w remediator.Workload) runtime.Object {
	if w.Kind != "Deployment" {
		return pod
	}
	var d appsv1.Deployment
	if err := r.Get(ctx, client.ObjectKey{Namespace: w.Namespace, Name: w.Name}, &d); err != nil {
		return pod
	}
	return &d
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

func (r *PodWatcher) dedupe() *dedupe {
	if r.seen == nil {
		r.seen = newDedupe(incidentTTL)
	}
	return r.seen
}

// SetupWithManager registers the watcher with the manager.
func (r *PodWatcher) SetupWithManager(mgr ctrl.Manager) error {
	r.dedupe()
	return ctrl.NewControllerManagedBy(mgr).
		For(&corev1.Pod{}).
		Named("podwatcher").
		Complete(r)
}

package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/slo"
)

// SLO condition reasons.
const (
	ReasonRulesReady                = "RulesReady"
	ReasonInvalidObjective          = "InvalidObjective"
	ReasonPrometheusOperatorMissing = "PrometheusOperatorMissing"

	// operatorMissingRetry is how often to retry when the PrometheusRule CRD
	// is not installed yet.
	operatorMissingRetry = 5 * time.Minute
)

// SLOReconciler turns each ServiceLevelObjective into a PrometheusRule with
// burn-rate alerts. The PrometheusRule is handled as unstructured, so
// NeuroOps does not depend on the Prometheus Operator's Go types and still
// runs where it is not installed.
type SLOReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=remediation.neuroops.io,resources=servicelevelobjectives,verbs=get;list;watch
// +kubebuilder:rbac:groups=remediation.neuroops.io,resources=servicelevelobjectives/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=monitoring.coreos.com,resources=prometheusrules,verbs=get;list;watch;create;update;patch

// Reconcile builds or updates the SLO's PrometheusRule.
func (r *SLOReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var s remediationv1alpha1.ServiceLevelObjective
	if err := r.Get(ctx, req.NamespacedName, &s); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	ruleName := s.Name + "-slo"

	budget, err := slo.ErrorBudget(s.Spec.Objective)
	if err != nil {
		return ctrl.Result{}, r.setStatus(ctx, &s, "", "", metav1.ConditionFalse, ReasonInvalidObjective, err.Error())
	}
	budgetText := percent(budget)
	groups, err := slo.Groups(slo.Spec{
		Name: s.Name, Namespace: s.Namespace, Service: s.Spec.Service, Objective: s.Spec.Objective,
		ErrorQuery: s.Spec.ErrorQuery, TotalQuery: s.Spec.TotalQuery, AlertLabels: s.Spec.AlertLabels,
	})
	if err != nil {
		return ctrl.Result{}, r.setStatus(ctx, &s, "", budgetText, metav1.ConditionFalse,
			ReasonInvalidObjective, err.Error())
	}
	groupsValue, err := toUnstructuredSlice(groups)
	if err != nil {
		return ctrl.Result{}, err
	}

	rule := &unstructured.Unstructured{}
	rule.SetAPIVersion("monitoring.coreos.com/v1")
	rule.SetKind("PrometheusRule")
	rule.SetNamespace(s.Namespace)
	rule.SetName(ruleName)
	op, err := controllerutil.CreateOrUpdate(ctx, r.Client, rule, func() error {
		labels := map[string]string{}
		maps.Copy(labels, s.Spec.RuleLabels)
		labels["app.kubernetes.io/managed-by"] = "neuroops"
		labels["neuroops.io/slo"] = s.Name
		rule.SetLabels(labels)
		if err := unstructured.SetNestedSlice(rule.Object, groupsValue, "spec", "groups"); err != nil {
			return err
		}
		return controllerutil.SetControllerReference(&s, rule, r.Scheme)
	})
	if meta.IsNoMatchError(err) {
		msg := "the PrometheusRule CRD is not installed: install the Prometheus Operator " +
			"(e.g. kube-prometheus-stack); retrying every " + operatorMissingRetry.String()
		err := r.setStatus(ctx, &s, "", budgetText, metav1.ConditionFalse, ReasonPrometheusOperatorMissing, msg)
		if err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: operatorMissingRetry}, nil
	}
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("apply PrometheusRule %s: %w", ruleName, err)
	}
	logf.FromContext(ctx).Info("SLO rules applied", "slo", s.Name, "rule", ruleName, "operation", op)
	return ctrl.Result{}, r.setStatus(ctx, &s, ruleName, budgetText, metav1.ConditionTrue, ReasonRulesReady,
		fmt.Sprintf("PrometheusRule %s %s with fast and slow burn-rate alerts", ruleName, op))
}

func (r *SLOReconciler) setStatus(
	ctx context.Context, s *remediationv1alpha1.ServiceLevelObjective,
	ruleName, budget string, status metav1.ConditionStatus, reason, message string,
) error {
	s.Status.ObservedGeneration = s.Generation
	s.Status.RuleName = ruleName
	s.Status.ErrorBudget = budget
	meta.SetStatusCondition(&s.Status.Conditions, metav1.Condition{
		Type: "Ready", Status: status, Reason: reason, Message: message, ObservedGeneration: s.Generation,
	})
	if err := r.Status().Update(ctx, s); err != nil {
		return fmt.Errorf("update SLO status: %w", err)
	}
	return nil
}

// toUnstructuredSlice converts typed rule groups to the []any form
// unstructured objects hold.
func toUnstructuredSlice(groups []slo.Group) ([]any, error) {
	raw, err := json.Marshal(groups)
	if err != nil {
		return nil, err
	}
	var out []any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func percent(budget float64) string {
	return fmt.Sprintf("%g%%", math.Round(budget*100*1000)/1000)
}

// SetupWithManager registers the reconciler. Generated PrometheusRules are not
// watched, so the controller starts even without the Prometheus Operator; a
// change to the SLO regenerates them.
func (r *SLOReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&remediationv1alpha1.ServiceLevelObjective{}).
		Named("servicelevelobjective").
		Complete(r)
}

package controller

import (
	"context"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/SamyBaouche/neuroops/pkg/remediator"
)

// ReasonRecovered is the event reason when a workload is healthy again.
const ReasonRecovered = "NeuroOpsRecovered"

// RecoveryWatcher closes incidents: when a Deployment with an open incident
// is fully available again, it records the time to recovery in
// neuroops_mttr_seconds and emits a NeuroOpsRecovered event.
type RecoveryWatcher struct {
	client.Client
	Incidents *IncidentTracker
	Recorder  EventRecorder
	// Now returns the current time. Tests replace it; nil means time.Now.
	Now func() time.Time
}

// Reconcile checks one Deployment.
func (r *RecoveryWatcher) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var d appsv1.Deployment
	key := remediator.Workload{Namespace: req.Namespace, Kind: "Deployment", Name: req.Name}.String()
	if err := r.Get(ctx, req.NamespacedName, &d); err != nil {
		if apierrors.IsNotFound(err) {
			// A deleted workload never recovers: drop its incident, without
			// an MTTR sample, or it would stay open until the next restart.
			r.Incidents.Close(key)
		}
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !fullyAvailable(&d) {
		return ctrl.Result{}, nil
	}
	start, rem, ok := r.Incidents.Close(key)
	if !ok {
		return ctrl.Result{}, nil
	}
	elapsed := r.now().Sub(start)
	mttrSeconds.WithLabelValues(rem).Observe(elapsed.Seconds())
	if r.Recorder != nil {
		r.Recorder.Eventf(&d, corev1.EventTypeNormal, ReasonRecovered,
			"[%s] %s is fully available again, %s after the incident was detected",
			rem, d.Name, elapsed.Round(time.Second))
	}
	logf.FromContext(ctx).Info("workload recovered", "workload", key, "remediator", rem,
		"mttrSeconds", elapsed.Seconds())
	return ctrl.Result{}, nil
}

// fullyAvailable is true when the latest spec is rolled out and every wanted
// replica is updated, ready and available.
func fullyAvailable(d *appsv1.Deployment) bool {
	want := int32(1)
	if d.Spec.Replicas != nil {
		want = *d.Spec.Replicas
	}
	s := d.Status
	return s.ObservedGeneration >= d.Generation &&
		s.UpdatedReplicas == want && s.ReadyReplicas == want && s.AvailableReplicas == want &&
		s.UnavailableReplicas == 0
}

func (r *RecoveryWatcher) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// SetupWithManager registers the watcher with the manager.
func (r *RecoveryWatcher) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&appsv1.Deployment{}).
		Named("recoverywatcher").
		Complete(r)
}

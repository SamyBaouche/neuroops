package controller

import (
	"context"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// PodWatcher watches pods and logs container failures.
// It is the detection entry point; remediators plug in here later (#5, #7).
type PodWatcher struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch

// Reconcile logs waiting reasons (CrashLoopBackOff, ImagePullBackOff, ...)
// and the last termination (OOMKilled, Error, ...) of each container.
func (r *PodWatcher) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if strings.HasPrefix(req.Namespace, "kube-") {
		return ctrl.Result{}, nil
	}
	log := logf.FromContext(ctx)

	var pod corev1.Pod
	if err := r.Get(ctx, req.NamespacedName, &pod); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	for _, cs := range pod.Status.ContainerStatuses {
		if w := cs.State.Waiting; w != nil && w.Reason != "" && w.Reason != "ContainerCreating" {
			log.Info("container waiting", "container", cs.Name, "reason", w.Reason, "restarts", cs.RestartCount)
		}
		if t := cs.LastTerminationState.Terminated; t != nil {
			log.Info("container terminated", "container", cs.Name, "reason", t.Reason,
				"exitCode", t.ExitCode, "restarts", cs.RestartCount)
		}
	}
	return ctrl.Result{}, nil
}

// SetupWithManager registers the watcher with the manager.
func (r *PodWatcher) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&corev1.Pod{}).
		Named("podwatcher").
		Complete(r)
}

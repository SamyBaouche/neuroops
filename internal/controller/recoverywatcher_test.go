package controller

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func histogramCount(t *testing.T, h *prometheus.HistogramVec, label string) uint64 {
	t.Helper()
	var m dto.Metric
	if err := h.WithLabelValues(label).(prometheus.Histogram).Write(&m); err != nil {
		t.Fatal(err)
	}
	return m.GetHistogram().GetSampleCount()
}

func deploymentWithStatus(available int32) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "api", Generation: 2},
		Spec:       appsv1.DeploymentSpec{Replicas: new(int32(2))},
		Status: appsv1.DeploymentStatus{
			ObservedGeneration: 2, UpdatedReplicas: 2, ReadyReplicas: available, AvailableReplicas: available,
			UnavailableReplicas: 2 - available,
		},
	}
}

func TestRecoveryWatcherRecordsMTTR(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	tracker := NewIncidentTracker()
	tracker.Open("shop/Deployment/api", "oomkill", now.Add(-90*time.Second))

	rec := record.NewFakeRecorder(5)
	req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "shop", Name: "api"}}
	before := histogramCount(t, mttrSeconds, "oomkill")

	// Still degraded: the incident stays open.
	w := &RecoveryWatcher{Client: fake.NewClientBuilder().WithObjects(deploymentWithStatus(1)).Build(),
		Incidents: tracker, Recorder: rec, Now: func() time.Time { return now }}
	if _, err := w.Reconcile(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if len(rec.Events) != 0 {
		t.Fatal("a degraded Deployment must not close the incident")
	}

	// Fully available: MTTR recorded once, event emitted.
	w.Client = fake.NewClientBuilder().WithObjects(deploymentWithStatus(2)).Build()
	if _, err := w.Reconcile(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := histogramCount(t, mttrSeconds, "oomkill") - before; got != 1 {
		t.Fatalf("mttr samples = %d, want 1", got)
	}
	event := <-rec.Events
	if !strings.Contains(event, "Normal "+ReasonRecovered) || !strings.Contains(event, "1m30s") {
		t.Errorf("event = %q", event)
	}

	// Already closed: nothing more.
	if _, err := w.Reconcile(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := histogramCount(t, mttrSeconds, "oomkill") - before; got != 1 {
		t.Fatalf("mttr samples = %d after a second reconcile, want 1", got)
	}

	// Deleted Deployment: the incident is dropped, without an MTTR sample.
	req.Name = "gone"
	tracker.Open("shop/Deployment/gone", "oomkill", now)
	if _, err := w.Reconcile(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if _, _, open := tracker.Close("shop/Deployment/gone"); open {
		t.Error("the incident of a deleted Deployment must not stay open")
	}
	if got := histogramCount(t, mttrSeconds, "oomkill") - before; got != 1 {
		t.Errorf("mttr samples = %d after a deletion, want 1", got)
	}
}

func TestIncidentTracker(t *testing.T) {
	t0 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	tr := NewIncidentTracker()
	tr.Open("a", "oomkill", t0)
	tr.Open("a", "crashloop", t0.Add(time.Minute))

	start, rem, ok := tr.Close("a")
	if !ok || !start.Equal(t0) || rem != "oomkill" {
		t.Fatalf("Close = %v %q %v, want the first incident kept", start, rem, ok)
	}
	if _, _, ok := tr.Close("a"); ok {
		t.Fatal("an incident closes once")
	}

	var nilTracker *IncidentTracker
	nilTracker.Open("a", "oomkill", t0)
	if _, _, ok := nilTracker.Close("a"); ok {
		t.Fatal("a nil tracker tracks nothing")
	}
}

func TestFullyAvailable(t *testing.T) {
	if !fullyAvailable(deploymentWithStatus(2)) {
		t.Error("2/2 available should be fully available")
	}
	if fullyAvailable(deploymentWithStatus(1)) {
		t.Error("1/2 available is not fully available")
	}
	stale := deploymentWithStatus(2)
	stale.Generation = 3
	if fullyAvailable(stale) {
		t.Error("a spec the controller has not observed yet is not rolled out")
	}
	noReplicas := deploymentWithStatus(1)
	noReplicas.Spec.Replicas = nil
	noReplicas.Status.UpdatedReplicas, noReplicas.Status.UnavailableReplicas = 1, 0
	if !fullyAvailable(noReplicas) {
		t.Error("replicas defaults to 1")
	}
}

package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
)

func fakeCluster(objects ...client.Object) client.Client {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = remediationv1alpha1.AddToScheme(scheme)
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).
		WithStatusSubresource(&appsv1.Deployment{}).Build()
}

// playCluster stands for the kubelet and the operator: it makes the app healthy,
// and reports the bad probe once.
func playCluster(ctx context.Context, c client.Client) {
	reported := false
	for ctx.Err() == nil {
		time.Sleep(20 * time.Millisecond)
		var d appsv1.Deployment
		if c.Get(ctx, client.ObjectKey{Namespace: demoNamespace, Name: demoApp}, &d) != nil {
			continue
		}
		if d.Status.AvailableReplicas == 0 {
			d.Status = appsv1.DeploymentStatus{Replicas: 1, UpdatedReplicas: 1, AvailableReplicas: 1}
			_ = c.Status().Update(ctx, &d)
		}
		if d.Spec.Template.Spec.Containers[0].ReadinessProbe.HTTPGet.Path == demoBadPath && !reported {
			reported = true
			t := metav1.Now()
			_ = c.Create(ctx, &corev1.Event{
				ObjectMeta:     metav1.ObjectMeta{Name: "e", Namespace: demoNamespace},
				InvolvedObject: corev1.ObjectReference{Kind: "Deployment", Namespace: demoNamespace, Name: demoApp},
				Reason:         "NeuroOpsRemediationPlanned", LastTimestamp: t, FirstTimestamp: t,
				Message: "[rollout] AI-proposed fix for shop-api: set readinessProbe.httpGet.path to / " +
					"(policy 00-neuroops-demo, mode dry-run)",
			})
		}
	}
}

func TestDemo(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := fakeCluster()
	go playCluster(ctx, c)
	var out bytes.Buffer
	d := Demo{Client: c, Steps: Steps{W: &out}, Image: DemoImage, Keep: true,
		Report: filepath.Join(t.TempDir(), "report.md")}
	if err := d.Run(ctx); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for _, want := range []string{"A healthy app is running", "AI-proposed fix", "Recovered.", "Report", "/healthz/ready -> /"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	saved, err := os.ReadFile(d.Report)
	if err != nil || !strings.Contains(string(saved), "| Recovered | yes, after") {
		t.Errorf("saved report: %v\n%s", err, saved)
	}
	dep, err := d.get(ctx)
	if err != nil || dep.Spec.Template.Spec.Containers[0].ReadinessProbe.HTTPGet.Path != demoPath {
		t.Errorf("the proposed fix was not applied: %v", err)
	}

	if err := d.Run(ctx); err == nil || !strings.Contains(err.Error(), "previous demo") {
		t.Errorf("a second run should refuse to start, got %v", err)
	}
	d.cleanup()
	var ns corev1.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: demoNamespace}, &ns); !apierrors.IsNotFound(err) {
		t.Errorf("the namespace should be deleted, got %v", err)
	}
}

func TestProposedPath(t *testing.T) {
	for summary, want := range map[string]string{
		"AI-proposed fix for shop-api: set readinessProbe.httpGet.path to /ready":                         "/ready",
		"set readinessProbe.httpGet.path to /, readinessProbe.periodSeconds to 5":                         "/",
		"the last change is not an image or resources change (probe, env, command...): revert it by hand": "",
	} {
		if got := proposedPath(summary); got != want {
			t.Errorf("proposedPath(%q) = %q, want %q", summary, got, want)
		}
	}
}

func TestDoctor(t *testing.T) {
	result := func(checks []Check) string {
		out := make([]string, 0, len(checks))
		for _, c := range checks {
			out = append(out, c.Name+"="+c.Result)
		}
		return strings.Join(out, " ")
	}
	empty := Doctor(context.Background(), fakeCluster())
	if got := result(empty); got != "Cluster=ok CRDs=ok Operator=failed Policies=failed Namespaces=warning" {
		t.Errorf("empty cluster: %s", got)
	}
	var b bytes.Buffer
	if err := WriteChecks(&b, Theme{}, empty, FormatTable); err == nil || !strings.Contains(b.String(), "→ Install the chart") {
		t.Errorf("want an error and a hint, got %v\n%s", err, b.String())
	}

	operator := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "neuroops-operator", Namespace: "neuroops-system",
			Labels: map[string]string{"app.kubernetes.io/name": "neuroops", "control-plane": "controller-manager"}},
		Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{
			Name: "manager", Image: "ghcr.io/samybaouche/neuroops:0.12.0",
			Env: []corev1.EnvVar{{Name: "NEUROOPS_AI_PROVIDER", Value: "bedrock"}},
		}}}}},
		Status: appsv1.DeploymentStatus{AvailableReplicas: 1},
	}
	policy := &remediationv1alpha1.RemediationPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "default"},
		Spec: remediationv1alpha1.RemediationPolicySpec{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"neuroops.io/enabled": "true"}}},
	}
	shop := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "shop", Labels: map[string]string{"neuroops.io/enabled": "true"}}}
	ready := Doctor(context.Background(), fakeCluster(operator, policy, shop))
	if got := result(ready); got != "Cluster=ok CRDs=ok Operator=ok Policies=ok Namespaces=ok AI advisor=ok" {
		t.Errorf("ready cluster: %s (%+v)", got, ready)
	}
	b.Reset()
	if err := WriteChecks(&b, Theme{}, ready, FormatTable); err != nil {
		t.Error(err)
	}
	for _, want := range []string{"neuroops:0.12.0", "default (dry-run)", "watching shop", "on, bedrock"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, b.String())
		}
	}
	policy.Spec.Mode = remediationv1alpha1.ModePR
	if got := result(Doctor(context.Background(), fakeCluster(operator, policy, shop))); !strings.Contains(got, "Policies=failed") {
		t.Errorf("pr mode without a repository should fail: %s", got)
	}
}

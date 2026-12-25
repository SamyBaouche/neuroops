package cli

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
)

const (
	demoNamespace = "neuroops-demo"
	demoApp       = "shop-api"
	// Policies are read in name order: this one wins in the demo namespace.
	demoPolicy  = "00-neuroops-demo"
	demoLabel   = "neuroops.io/demo"
	demoBadPath = "/healthz/ready"

	// DemoImage is public, so that the demo runs on any cluster.
	DemoImage = "public.ecr.aws/nginx/nginx:1.29-alpine"
	demoPath  = "/"
	demoPort  = 80
)

// Demo breaks an app in its own namespace, shows what NeuroOps finds, then applies
// the proposed fix. It touches nothing outside its namespace and its policy.
type Demo struct {
	Client client.Client
	Steps  Steps
	Image  string
	Keep   bool
}

// Run plays the demo from the healthy app to the recovery.
func (d Demo) Run(ctx context.Context) error {
	if err := d.setup(ctx); err != nil {
		return err
	}
	if !d.Keep {
		defer d.cleanup()
	}
	if err := d.Steps.Wait(ctx, "Starting a healthy app", 3*time.Minute, d.healthy(ctx)); err != nil {
		return err
	}
	d.Steps.Done("A healthy app is running: %s", demoApp)

	if err := d.setProbe(ctx, demoBadPath); err != nil {
		return err
	}
	broken := time.Now()
	d.Steps.Done("A bad change is deployed: the readiness probe now calls %s, which does not exist", demoBadPath)

	var inc Incident
	err := d.Steps.Wait(ctx, "Waiting for NeuroOps (Kubernetes needs 45 s to call the rollout stuck)", 4*time.Minute,
		func() (bool, error) {
			incidents, err := LoadIncidents(ctx, d.Client, demoNamespace)
			if err != nil || len(incidents) == 0 {
				return false, err
			}
			inc = incidents[0]
			return true, nil
		})
	if err != nil {
		return fmt.Errorf("%w. Is the operator running? kubectl neuroops doctor", err)
	}
	d.Steps.Done("NeuroOps answered %s after the bad change", Age(time.Now(), broken))
	_, _ = fmt.Fprintln(d.Steps.W)
	if err := Explain(d.Steps.W, d.Steps.Theme, inc, FormatTable, time.Now()); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(d.Steps.W)

	path := proposedPath(inc.Summary)
	if path == "" {
		d.Steps.Done("No fix proposed: a rule cannot guess the right path. The AI advisor can (Helm value ai.enabled)")
		return nil
	}
	if err := d.setProbe(ctx, path); err != nil {
		return err
	}
	d.Steps.Done("The proposed fix is applied. In real life, you merge a pull request and Argo CD does this")
	if err := d.Steps.Wait(ctx, "Waiting for the app", 2*time.Minute, d.healthy(ctx)); err != nil {
		return err
	}
	d.Steps.Done("Recovered. %s from the bad change to a healthy app", Age(time.Now(), broken))
	return nil
}

var proposedPathRE = regexp.MustCompile(`readinessProbe\.httpGet\.path to (/[^\s,]*)`)

// proposedPath reads the new probe path from the decision, "" when there is none.
func proposedPath(summary string) string {
	if m := proposedPathRE.FindStringSubmatch(summary); m != nil {
		return m[1]
	}
	return ""
}

func (d Demo) setup(ctx context.Context) error {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: demoNamespace, Labels: map[string]string{demoLabel: "true"}}}
	if err := d.Client.Create(ctx, ns); apierrors.IsAlreadyExists(err) {
		return errors.New("a previous demo is still being removed: wait a minute, or run kubectl delete namespace " +
			demoNamespace)
	} else if err != nil {
		return err
	}
	policy := &remediationv1alpha1.RemediationPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: demoPolicy},
		Spec: remediationv1alpha1.RemediationPolicySpec{
			Mode:              remediationv1alpha1.ModeDryRun,
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{demoLabel: "true"}},
		},
	}
	if err := d.Client.Create(ctx, policy); err != nil && !apierrors.IsAlreadyExists(err) {
		d.cleanup()
		return fmt.Errorf("creating the policy (is NeuroOps installed?): %w", err)
	}
	if err := d.Client.Create(ctx, demoDeployment(d.Image)); err != nil {
		d.cleanup()
		return err
	}
	return nil
}

func demoDeployment(image string) *appsv1.Deployment {
	labels := map[string]string{"app": demoApp}
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: demoApp, Namespace: demoNamespace},
		Spec: appsv1.DeploymentSpec{
			Replicas:                new(int32(1)),
			ProgressDeadlineSeconds: new(int32(45)),
			Selector:                &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{Containers: []corev1.Container{{
					Name: "api", Image: image,
					Ports: []corev1.ContainerPort{{ContainerPort: demoPort}},
					Resources: corev1.ResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceCPU: resource.MustParse("10m"), corev1.ResourceMemory: resource.MustParse("32Mi"),
						},
						Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("64Mi")},
					},
					ReadinessProbe: &corev1.Probe{
						PeriodSeconds: 2,
						ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{
							Path: demoPath, Port: intstr.FromInt32(demoPort),
						}},
					},
				}}},
			},
		},
	}
}

func (d Demo) get(ctx context.Context) (*appsv1.Deployment, error) {
	var dep appsv1.Deployment
	err := d.Client.Get(ctx, client.ObjectKey{Namespace: demoNamespace, Name: demoApp}, &dep)
	return &dep, err
}

func (d Demo) setProbe(ctx context.Context, path string) error {
	dep, err := d.get(ctx)
	if err != nil {
		return err
	}
	base := dep.DeepCopy()
	dep.Spec.Template.Spec.Containers[0].ReadinessProbe.HTTPGet.Path = path
	return d.Client.Patch(ctx, dep, client.MergeFrom(base))
}

// healthy reports when the latest version runs, and the previous one is gone.
func (d Demo) healthy(ctx context.Context) func() (bool, error) {
	return func() (bool, error) {
		dep, err := d.get(ctx)
		if err != nil {
			return false, err
		}
		s := dep.Status
		return s.ObservedGeneration >= dep.Generation && s.UpdatedReplicas == 1 && s.AvailableReplicas == 1 &&
			s.Replicas == 1, nil
	}
}

// cleanup also runs after Ctrl-C, so it does not use the command's context.
func (d Demo) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: demoNamespace}}
	policy := &remediationv1alpha1.RemediationPolicy{ObjectMeta: metav1.ObjectMeta{Name: demoPolicy}}
	var left []string
	for name, obj := range map[string]client.Object{"namespace " + demoNamespace: ns, "remediationpolicy " + demoPolicy: policy} {
		if err := d.Client.Delete(ctx, obj); client.IgnoreNotFound(err) != nil {
			left = append(left, name)
		}
	}
	if len(left) > 0 {
		_, _ = fmt.Fprintln(d.Steps.W, d.Steps.Theme.yellow("Not removed: "+strings.Join(left, ", ")))
	}
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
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
	// demoDeadline is when Kubernetes calls the rollout stuck.
	demoDeadline = 45 * time.Second
)

// Demo breaks an app in its own namespace, shows what NeuroOps finds, then applies
// the proposed fix. It touches nothing outside its namespace and its policy.
type Demo struct {
	Client client.Client
	Steps  Steps
	Image  string
	Keep   bool
	// Report is the file that receives the final report in Markdown, if any.
	Report string
	// Pause is the time left to read the diagnosis before the report.
	Pause time.Duration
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

	result := demoResult{Incident: inc, Answered: time.Since(broken), At: broken}
	result.Fix = proposedPath(inc.Summary)
	if result.Fix == "" {
		if len(inc.Advice) > 0 {
			d.Steps.Done("The AI explained the failure but proposed no change this time")
		} else {
			d.Steps.Done("No fix proposed: a rule cannot guess the right path. The AI advisor can (Helm value ai.enabled)")
		}
		return d.report(result)
	}
	path := result.Fix
	if err := d.setProbe(ctx, path); err != nil {
		return err
	}
	d.Steps.Done("The proposed fix is applied. In real life, you merge a pull request and Argo CD does this")
	if err := d.Steps.Wait(ctx, "Waiting for the app", 2*time.Minute, d.healthy(ctx)); err != nil {
		return err
	}
	result.Recovered = time.Since(broken)
	d.Steps.Done("Recovered. %s from the bad change to a healthy app", Age(time.Now(), broken))
	return d.report(result)
}

// demoResult is what the final report says.
type demoResult struct {
	Incident            Incident
	Fix                 string // the new probe path, empty without a proposal
	At                  time.Time
	Answered, Recovered time.Duration
}

func (r demoResult) rows() [][2]string {
	cause, confidence := r.Incident.Summary, ""
	if len(r.Incident.Advice) > 0 {
		cause = r.Incident.Advice[0]
		if m := confidenceRE.FindStringSubmatch(cause); m != nil {
			cause, confidence = m[2], " ("+m[1]+"% confident)"
		}
	}
	fix, recovered := "none proposed", "no"
	if r.Fix != "" {
		fix = "readinessProbe.httpGet.path: " + demoBadPath + " -> " + r.Fix
		recovered = "yes, after " + seconds(r.Recovered)
	}
	return [][2]string{
		{"Failure", "readiness probe changed from " + demoPath + " to " + demoBadPath},
		{"Cause found", cause + confidence},
		{"Fix proposed", fix},
		{"Answer", "after " + seconds(r.Answered) + ", 45 s of which is Kubernetes waiting"},
		{"Recovered", recovered},
	}
}

// report prints the summary of the run, and keeps it in a file when asked.
func (d Demo) report(r demoResult) error {
	th := d.Steps.Theme
	headline := th.yellow("● Explained in " + seconds(r.Answered) + ", no fix proposed")
	segments := []segment{
		{"Kubernetes waits", min(r.Answered, demoDeadline), th.dim},
		{"NeuroOps explains", max(r.Answered-demoDeadline, 0), th.accent},
	}
	if r.Fix != "" {
		headline = th.green("✔ Recovered in " + seconds(r.Recovered))
		segments = append(segments, segment{"fix and restart", r.Recovered - r.Answered, th.green})
	}

	rows := r.rows()
	var md strings.Builder
	fmt.Fprintf(&md, "# NeuroOps demo, %s\n\n| | |\n| --- | --- |\n", r.At.UTC().Format("2006-01-02 15:04 UTC"))
	for _, row := range rows {
		fmt.Fprintf(&md, "| %s | %s |\n", row[0], strings.ReplaceAll(row[1], "|", "\\|"))
	}
	b := "\n" + reportCard(th, headline, rows, segments, reportCols)
	if d.Report != "" {
		if err := os.WriteFile(d.Report, []byte(md.String()), 0o644); err != nil {
			return err
		}
		b += "  " + th.dim("Saved in "+d.Report) + "\n"
	}
	// The diagnosis is above: leave time to read it. Everything is measured already.
	time.Sleep(d.Pause)
	_, err := fmt.Fprint(d.Steps.W, b)
	return err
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
			ProgressDeadlineSeconds: new(int32(demoDeadline / time.Second)),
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

package controller

import (
	"bytes"
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/audit"
	"github.com/SamyBaouche/neuroops/pkg/gitops"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
	"github.com/SamyBaouche/neuroops/pkg/remediators/oomkill"
	"github.com/SamyBaouche/neuroops/pkg/reports"
)

const operatorNamespace = "neuroops-system"

// fakeOpener records pull request requests instead of calling GitHub.
type fakeOpener struct {
	url      string
	requests []gitops.Request
}

func (f *fakeOpener) Open(_ context.Context, req gitops.Request) (gitops.Result, error) {
	f.requests = append(f.requests, req)
	return gitops.Result{URL: f.url}, nil
}

// These tests drive the PodWatcher against envtest: a real API server with
// no kubelet, so the OOMKilled status is written by the test.
// counterValue reads a Prometheus counter's current value.
func counterValue(c prometheus.Counter) float64 {
	var m dto.Metric
	Expect(c.Write(&m)).To(Succeed())
	return m.GetCounter().GetValue()
}

// diagnosisOnly is a remediator whose plans are always diagnoses, to test how
// the controller reports ReportOnly plans.
type diagnosisOnly struct{}

func (diagnosisOnly) Name() string { return "diagnosis" }

func (diagnosisOnly) Detect(_ context.Context, obj client.Object) (*remediator.Finding, error) {
	return &remediator.Finding{
		Remediator: "diagnosis",
		Workload:   remediator.Workload{Namespace: obj.GetNamespace(), Kind: "Deployment", Name: "api"},
		Container:  "api",
		Reason:     "ImagePullBackOff",
	}, nil
}

func (diagnosisOnly) Plan(
	_ context.Context, f *remediator.Finding, _ *remediationv1alpha1.RemediationPolicySpec,
) (*remediator.Plan, error) {
	return &remediator.Plan{Finding: f, Summary: "api: registry refused to pull", ReportOnly: true}, nil
}

var _ = Describe("PodWatcher in dry-run mode", func() {
	const hash = "7d9f8c6b5"

	newWatcher := func() (*PodWatcher, *record.FakeRecorder) {
		reg := remediator.NewRegistry()
		reg.MustRegister(oomkill.New())
		rec := record.NewFakeRecorder(10)
		return &PodWatcher{Client: k8sClient, Scheme: k8sClient.Scheme(), Registry: reg, Recorder: rec}, rec
	}

	createNamespace := func(name string, enabled bool) {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
		if enabled {
			ns.Labels = map[string]string{"neuroops.io/enabled": "true"}
		}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
	}

	// createOOMKilledPod creates a Deployment and one of its pods, then marks
	// the pod's container as OOMKilled with a 256Mi limit.
	createOOMKilledPod := func(namespace string, annotations map[string]string) types.NamespacedName {
		podLabels := map[string]string{"app": "api", "pod-template-hash": hash}
		container := corev1.Container{
			Name:  "api",
			Image: "busybox",
			Resources: corev1.ResourceRequirements{
				Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("256Mi")},
			},
		}
		dep := &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "api", Annotations: annotations},
			Spec: appsv1.DeploymentSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "api"}},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "api"}},
					Spec:       corev1.PodSpec{Containers: []corev1.Container{container}},
				},
			},
		}
		Expect(k8sClient.Create(ctx, dep)).To(Succeed())

		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: namespace,
				Name:      "api-" + hash + "-abcde",
				Labels:    podLabels,
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "api-" + hash,
					UID: "00000000-0000-0000-0000-000000000001", Controller: new(true),
				}},
			},
			Spec: corev1.PodSpec{Containers: []corev1.Container{container}},
		}
		Expect(k8sClient.Create(ctx, pod)).To(Succeed())

		pod.Status.Phase = corev1.PodRunning
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{
			Name:         "api",
			Image:        "busybox",
			RestartCount: 3,
			State: corev1.ContainerState{
				Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"},
			},
			LastTerminationState: corev1.ContainerState{
				Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137},
			},
		}}
		Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())
		return client.ObjectKeyFromObject(pod)
	}

	createPolicyWith := func(name string, spec remediationv1alpha1.RemediationPolicySpec) *remediationv1alpha1.RemediationPolicy {
		spec.NamespaceSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"neuroops.io/enabled": "true"}}
		p := &remediationv1alpha1.RemediationPolicy{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: spec}
		Expect(k8sClient.Create(ctx, p)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, p)).To(Succeed()) })
		return p
	}
	createPolicy := func(name string) *remediationv1alpha1.RemediationPolicy {
		return createPolicyWith(name, remediationv1alpha1.RemediationPolicySpec{Mode: remediationv1alpha1.ModeDryRun})
	}
	prSpec := remediationv1alpha1.RemediationPolicySpec{
		Mode: remediationv1alpha1.ModePR,
		GitOps: &remediationv1alpha1.GitOpsSpec{
			Repository:     "acme/infra",
			TokenSecretRef: remediationv1alpha1.SecretKeyRef{Name: "neuroops-github"},
		},
	}
	valuesAnnotation := map[string]string{AnnotationValuesPath: "charts/api/values.yaml"}

	It("reports an OOMKill exactly once and records it on the policy", func() {
		createNamespace("oom-enabled", true)
		policy := createPolicy("dry-run-policy")
		key := createOOMKilledPod("oom-enabled", nil)
		watcher, rec := newWatcher()
		watcher.Incidents = NewIncidentTracker()
		findingsBefore := counterValue(findingsTotal.WithLabelValues("oomkill"))
		reportedBefore := counterValue(remediationsTotal.WithLabelValues("oomkill", "dry-run", "reported"))

		_, err := watcher.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())

		Expect(rec.Events).To(HaveLen(1))
		event := <-rec.Events
		Expect(event).To(ContainSubstring("Warning " + ReasonRemediationPlanned))
		Expect(event).To(ContainSubstring("from 256Mi to 384Mi"))
		Expect(event).To(ContainSubstring("mode dry-run"))

		By("reconciling the same pod again")
		_, err = watcher.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(rec.Events).To(BeEmpty(), "the same incident must not be reported twice")

		By("checking the metrics and the open incident")
		Expect(counterValue(findingsTotal.WithLabelValues("oomkill")) - findingsBefore).To(Equal(1.0))
		Expect(counterValue(remediationsTotal.WithLabelValues("oomkill", "dry-run", "reported")) -
			reportedBefore).To(Equal(1.0))
		_, rem, open := watcher.Incidents.Close("oom-enabled/Deployment/api")
		Expect(open).To(BeTrue())
		Expect(rem).To(Equal("oomkill"))

		By("checking the policy status")
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(policy), policy)).To(Succeed())
		Expect(policy.Status.LastRemediation).NotTo(BeNil())
		Expect(policy.Status.LastRemediation.Result).To(Equal("reported"))
		Expect(policy.Status.LastRemediation.Workload).To(Equal("oom-enabled/Deployment/api"))
	})

	It("opens a pull request in pr mode", func() {
		createNamespace("oom-pr", true)
		createNamespace(operatorNamespace, false)
		secret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: operatorNamespace, Name: "neuroops-github"},
			Data:       map[string][]byte{"token": []byte("ghp_test\n")},
		}
		Expect(k8sClient.Create(ctx, secret)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, secret)).To(Succeed()) })
		policy := createPolicyWith("pr-policy", prSpec)
		key := createOOMKilledPod("oom-pr", valuesAnnotation)

		watcher, rec := newWatcher()
		opener := &fakeOpener{url: "https://github.com/acme/infra/pull/7"}
		watcher.Opener, watcher.SecretReader, watcher.Namespace = opener, k8sClient, operatorNamespace

		_, err := watcher.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())

		Expect(rec.Events).To(HaveLen(1))
		event := <-rec.Events
		Expect(event).To(ContainSubstring("Normal " + ReasonPullRequestOpened))
		Expect(event).To(ContainSubstring("https://github.com/acme/infra/pull/7"))

		Expect(opener.requests).To(HaveLen(1))
		req := opener.requests[0]
		Expect(req.Repository).To(Equal("acme/infra"))
		Expect(req.BaseBranch).To(Equal("main"))
		Expect(req.Branch).To(Equal("neuroops/oomkill-oom-pr-api-api"))
		Expect(req.Path).To(Equal("charts/api/values.yaml"))
		Expect(req.Edits).To(Equal([]gitops.Edit{{Key: "resources.limits.memory", Value: "384Mi"}}))
		Expect(req.Token).To(Equal("ghp_test"))
		Expect(req.Body).To(ContainSubstring("OOMKilled"))
		Expect(req.Body).To(ContainSubstring("| `charts/api/values.yaml` | `resources.limits.memory` | 256Mi | 384Mi |"))

		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(policy), policy)).To(Succeed())
		Expect(policy.Status.LastRemediation.Result).To(Equal("pr-opened"))
		Expect(policy.Status.LastRemediation.PullRequestURL).To(Equal("https://github.com/acme/infra/pull/7"))
	})

	It("reports a failure when the token Secret is missing", func() {
		createNamespace("oom-pr-nosecret", true)
		policy := createPolicyWith("pr-policy-nosecret", prSpec)
		key := createOOMKilledPod("oom-pr-nosecret", valuesAnnotation)

		watcher, rec := newWatcher()
		opener := &fakeOpener{url: "https://example.invalid"}
		watcher.Opener, watcher.SecretReader, watcher.Namespace = opener, k8sClient, "no-such-namespace"

		_, err := watcher.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(rec.Events).To(Receive(ContainSubstring("Warning " + ReasonPullRequestFailed)))
		Expect(opener.requests).To(BeEmpty())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(policy), policy)).To(Succeed())
		Expect(policy.Status.LastRemediation.Result).To(Equal("failed"))
	})

	It("reports a diagnosis without opening a pull request, even in pr mode", func() {
		createNamespace("diag-pr", true)
		policy := createPolicyWith("pr-policy-diagnosis", prSpec)
		key := createOOMKilledPod("diag-pr", valuesAnnotation)

		reg := remediator.NewRegistry()
		reg.MustRegister(diagnosisOnly{})
		rec := record.NewFakeRecorder(10)
		opener := &fakeOpener{url: "https://example.invalid"}
		watcher := &PodWatcher{Client: k8sClient, Scheme: k8sClient.Scheme(), Registry: reg, Recorder: rec,
			Opener: opener, SecretReader: k8sClient, Namespace: operatorNamespace}

		_, err := watcher.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(rec.Events).To(Receive(And(
			ContainSubstring("Warning "+ReasonDiagnosis),
			ContainSubstring("registry refused to pull"),
		)))
		Expect(opener.requests).To(BeEmpty())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(policy), policy)).To(Succeed())
		Expect(policy.Status.LastRemediation.Result).To(Equal("diagnosed"))
	})

	It("skips namespaces excluded by the policy guardrails", func() {
		createNamespace("oom-excluded", true)
		spec := remediationv1alpha1.RemediationPolicySpec{
			Mode:       remediationv1alpha1.ModeDryRun,
			Guardrails: &remediationv1alpha1.GuardrailsSpec{ExcludedNamespaces: []string{"oom-excluded"}},
		}
		createPolicyWith("excluding-policy", spec)
		key := createOOMKilledPod("oom-excluded", nil)
		watcher, rec := newWatcher()

		_, err := watcher.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(rec.Events).To(BeEmpty())
	})

	It("stores a report, and reports a new revision as a new incident", func() {
		createNamespace("oom-revision", true)
		createPolicyWith("report-policy", remediationv1alpha1.RemediationPolicySpec{Mode: remediationv1alpha1.ModeDryRun})
		key := createOOMKilledPod("oom-revision", nil)
		watcher, _ := newWatcher()
		store := &fakeReports{}
		watcher.Reports, watcher.MemoryUSDPerGiBHour = store, 0.001

		reconcileTwice := func() {
			for range 2 {
				_, err := watcher.Reconcile(ctx, reconcile.Request{NamespacedName: key})
				Expect(err).NotTo(HaveOccurred())
			}
		}
		reconcileTwice()
		Expect(store.reports).To(HaveLen(1))
		Expect(store.reports[0].Result).To(Equal("reported"))
		Expect(store.reports[0].Changes).NotTo(BeEmpty())

		var list appsv1.DeploymentList
		Expect(k8sClient.List(ctx, &list, client.InNamespace("oom-revision"))).To(Succeed())
		Expect(list.Items).To(HaveLen(1))
		d := &list.Items[0]
		metav1.SetMetaDataAnnotation(&d.ObjectMeta, revisionAnnotation, "2")
		Expect(k8sClient.Update(ctx, d)).To(Succeed())
		reconcileTwice()
		Expect(store.reports).To(HaveLen(2))
	})

	It("rate-limits pull requests per namespace and audits every decision", func() {
		createNamespace("oom-ratelimit", true)
		secret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: operatorNamespace, Name: "neuroops-github"},
			Data:       map[string][]byte{"token": []byte("ghp_test")},
		}
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: operatorNamespace}}
		Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, ns))).To(Succeed())
		Expect(k8sClient.Create(ctx, secret)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, secret)).To(Succeed()) })

		spec := *prSpec.DeepCopy()
		spec.Guardrails = &remediationv1alpha1.GuardrailsSpec{MaxPullRequestsPerHour: new(int32(1))}
		policy := createPolicyWith("pr-policy-ratelimit", spec)
		key := createOOMKilledPod("oom-ratelimit", valuesAnnotation)

		watcher, rec := newWatcher()
		opener := &fakeOpener{url: "https://github.com/acme/infra/pull/8"}
		var auditLog bytes.Buffer
		watcher.Opener, watcher.SecretReader, watcher.Namespace = opener, k8sClient, operatorNamespace
		watcher.Audit = audit.New(&auditLog)

		_, err := watcher.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(rec.Events).To(Receive(ContainSubstring(ReasonPullRequestOpened)))

		By("seeing a new incident in the same namespace within the hour")
		watcher.seen = nil
		_, err = watcher.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(rec.Events).To(Receive(And(
			ContainSubstring("Warning "+ReasonRemediationRefused),
			ContainSubstring("already 1 pull requests in namespace oom-ratelimit"),
		)))
		Expect(opener.requests).To(HaveLen(1))
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(policy), policy)).To(Succeed())
		Expect(policy.Status.LastRemediation.Result).To(Equal("rate-limited"))

		By("reading the audit log")
		lines := bytes.Split(bytes.TrimSpace(auditLog.Bytes()), []byte("\n"))
		Expect(lines).To(HaveLen(2))
		Expect(string(lines[0])).To(And(ContainSubstring(`"result":"pr-opened"`), ContainSubstring(`"to":"384Mi"`)))
		Expect(string(lines[1])).To(ContainSubstring(`"result":"rate-limited"`))
	})

	It("ignores namespaces that no policy selects", func() {
		createNamespace("oom-not-selected", false)
		createPolicy("selective-policy")
		key := createOOMKilledPod("oom-not-selected", nil)
		watcher, rec := newWatcher()

		_, err := watcher.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(rec.Events).To(BeEmpty())
	})
})

var _ = Describe("selects", func() {
	It("matches every namespace when the selector is nil", func() {
		Expect(selects(nil, nil)).To(BeTrue())
	})

	It("matches on labels", func() {
		sel := &metav1.LabelSelector{MatchLabels: map[string]string{"team": "a"}}
		Expect(selects(sel, map[string]string{"team": "a"})).To(BeTrue())
		Expect(selects(sel, map[string]string{"team": "b"})).To(BeFalse())
	})
})

var _ = Describe("pull request helpers", func() {
	It("maps plan paths to Helm values keys", func() {
		Expect(valuesKey("containers[api].resources.limits.memory", "")).To(Equal("resources.limits.memory"))
		Expect(valuesKey("containers[api].resources.limits.memory", "api")).To(Equal("api.resources.limits.memory"))
		Expect(valuesKey("replicas", "")).To(Equal("replicas"))
	})

	It("builds a safe, deterministic branch name", func() {
		f := &remediator.Finding{
			Remediator: "oomkill",
			Workload:   remediator.Workload{Namespace: "Demo", Kind: "Deployment", Name: "api_v2"},
			Container:  "web",
		}
		Expect(branchName(f)).To(Equal("neuroops/oomkill-demo-api-v2-web"))
	})
})

type fakeReports struct{ reports []reports.Report }

func (f *fakeReports) Put(_ context.Context, r reports.Report) error {
	f.reports = append(f.reports, r)
	return nil
}

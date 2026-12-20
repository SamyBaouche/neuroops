package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
	"github.com/SamyBaouche/neuroops/pkg/remediators/oomkill"
)

// These tests drive the PodWatcher against envtest: a real API server with
// no kubelet, so the OOMKilled status is written by the test.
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
	createOOMKilledPod := func(namespace string) types.NamespacedName {
		podLabels := map[string]string{"app": "api", "pod-template-hash": hash}
		container := corev1.Container{
			Name:  "api",
			Image: "busybox",
			Resources: corev1.ResourceRequirements{
				Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("256Mi")},
			},
		}
		dep := &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "api"},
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
					UID: "00000000-0000-0000-0000-000000000001", Controller: ptr.To(true),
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

	createPolicy := func(name string) *remediationv1alpha1.RemediationPolicy {
		p := &remediationv1alpha1.RemediationPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: remediationv1alpha1.RemediationPolicySpec{
				Mode: remediationv1alpha1.ModeDryRun,
				NamespaceSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"neuroops.io/enabled": "true"},
				},
			},
		}
		Expect(k8sClient.Create(ctx, p)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, p)).To(Succeed()) })
		return p
	}

	It("reports an OOMKill exactly once and records it on the policy", func() {
		createNamespace("oom-enabled", true)
		policy := createPolicy("dry-run-policy")
		key := createOOMKilledPod("oom-enabled")
		watcher, rec := newWatcher()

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

		By("checking the policy status")
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(policy), policy)).To(Succeed())
		Expect(policy.Status.LastRemediation).NotTo(BeNil())
		Expect(policy.Status.LastRemediation.Result).To(Equal("reported"))
		Expect(policy.Status.LastRemediation.Workload).To(Equal("oom-enabled/Deployment/api"))
	})

	It("ignores namespaces that no policy selects", func() {
		createNamespace("oom-not-selected", false)
		createPolicy("selective-policy")
		key := createOOMKilledPod("oom-not-selected")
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

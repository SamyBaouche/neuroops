package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
)

// envtest has no Prometheus Operator, so these tests cover the CRD schema and
// the "operator missing" path. The rules themselves are tested in pkg/slo.
var _ = Describe("ServiceLevelObjective", func() {
	const ns = "slo-test"

	BeforeEach(func() {
		n := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}
		Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, n))).To(Succeed())
	})

	newSLO := func(name, objective string) *remediationv1alpha1.ServiceLevelObjective {
		return &remediationv1alpha1.ServiceLevelObjective{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
			Spec: remediationv1alpha1.ServiceLevelObjectiveSpec{
				Service:    "api",
				Objective:  objective,
				ErrorQuery: `http_requests_total{job="api",code=~"5.."}`,
				TotalQuery: `http_requests_total{job="api"}`,
			},
		}
	}
	create := func(s *remediationv1alpha1.ServiceLevelObjective) error {
		err := k8sClient.Create(ctx, s)
		if err == nil {
			DeferCleanup(func() { Expect(k8sClient.Delete(ctx, s)).To(Succeed()) })
		}
		return err
	}
	reconcileSLO := func(s *remediationv1alpha1.ServiceLevelObjective) reconcile.Result {
		r := &SLOReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
		res, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(s)})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(s), s)).To(Succeed())
		return res
	}

	It("defaults the window to 30d", func() {
		s := newSLO("defaults", "99.5")
		Expect(create(s)).To(Succeed())
		Expect(s.Spec.Window).To(Equal("30d"))
	})

	It("rejects an objective that is not a percentage", func() {
		Expect(apierrors.IsInvalid(create(newSLO("bad-objective", "99,5")))).To(BeTrue())
		Expect(apierrors.IsInvalid(create(newSLO("too-big", "100.5")))).To(BeTrue())
	})

	It("rejects a window the burn-rate thresholds do not fit", func() {
		s := newSLO("bad-window", "99.5")
		s.Spec.Window = "7d"
		Expect(apierrors.IsInvalid(create(s))).To(BeTrue())
	})

	It("reports a missing Prometheus Operator and retries later", func() {
		s := newSLO("no-operator", "99.5")
		Expect(create(s)).To(Succeed())

		res := reconcileSLO(s)
		Expect(res.RequeueAfter).To(Equal(operatorMissingRetry))
		ready := meta.FindStatusCondition(s.Status.Conditions, "Ready")
		Expect(ready).NotTo(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(ReasonPrometheusOperatorMissing))
		Expect(s.Status.ErrorBudget).To(Equal("0.5%"))
	})

	It("flags an objective with no error budget", func() {
		s := newSLO("zero", "0")
		Expect(create(s)).To(Succeed())

		res := reconcileSLO(s)
		Expect(res.RequeueAfter).To(BeZero())
		ready := meta.FindStatusCondition(s.Status.Conditions, "Ready")
		Expect(ready).NotTo(BeNil())
		Expect(ready.Reason).To(Equal(ReasonInvalidObjective))
	})
})

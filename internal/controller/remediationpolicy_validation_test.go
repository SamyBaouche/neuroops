package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
)

// These tests run against the real API server started by envtest, so they
// check the CRD schema itself: defaults, enums, ranges and CEL rules.
var _ = Describe("RemediationPolicy validation", func() {
	newPolicy := func(name string, spec remediationv1alpha1.RemediationPolicySpec) *remediationv1alpha1.RemediationPolicy {
		return &remediationv1alpha1.RemediationPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec:       spec,
		}
	}

	createAndCleanup := func(p *remediationv1alpha1.RemediationPolicy) error {
		err := k8sClient.Create(ctx, p)
		if err == nil {
			DeferCleanup(func() { Expect(k8sClient.Delete(ctx, p)).To(Succeed()) })
		}
		return err
	}

	It("applies safe defaults to an empty spec", func() {
		p := newPolicy("defaults", remediationv1alpha1.RemediationPolicySpec{})
		Expect(createAndCleanup(p)).To(Succeed())

		Expect(p.Spec.Mode).To(Equal(remediationv1alpha1.ModeDryRun))
		Expect(p.Spec.Remediators).NotTo(BeNil())
		oom := p.Spec.Remediators.OOMKill
		Expect(oom).NotTo(BeNil())
		Expect(*oom.Enabled).To(BeTrue())
		Expect(*oom.IncreasePercent).To(Equal(int32(50)))
		Expect(oom.MaxMemory.Cmp(resource.MustParse("2Gi"))).To(Equal(0))
	})

	It("applies guardrail defaults", func() {
		p := newPolicy("guardrail-defaults", remediationv1alpha1.RemediationPolicySpec{})
		Expect(createAndCleanup(p)).To(Succeed())

		g := p.Spec.Guardrails
		Expect(g).NotTo(BeNil())
		Expect(*g.MaxPullRequestsPerHour).To(Equal(int32(3)))
		Expect(*g.MaxReplicas).To(Equal(int32(10)))
		Expect(g.MaxMemory.Cmp(resource.MustParse("4Gi"))).To(Equal(0))
		Expect(g.AllowAuto).To(BeFalse())
		Expect(*p.Spec.Remediators.Rollout.Enabled).To(BeTrue())
	})

	It("rejects auto mode unless guardrails.allowAuto is true", func() {
		p := newPolicy("auto-locked", remediationv1alpha1.RemediationPolicySpec{Mode: remediationv1alpha1.ModeAuto})
		err := createAndCleanup(p)
		Expect(apierrors.IsInvalid(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("auto mode needs guardrails.allowAuto: true"))

		p = newPolicy("auto-allowed", remediationv1alpha1.RemediationPolicySpec{
			Mode:       remediationv1alpha1.ModeAuto,
			Guardrails: &remediationv1alpha1.GuardrailsSpec{AllowAuto: true},
		})
		Expect(createAndCleanup(p)).To(Succeed())
	})

	It("rejects maxPullRequestsPerHour out of range", func() {
		p := newPolicy("bad-rate", remediationv1alpha1.RemediationPolicySpec{
			Guardrails: &remediationv1alpha1.GuardrailsSpec{MaxPullRequestsPerHour: new(int32(0))},
		})
		Expect(apierrors.IsInvalid(createAndCleanup(p))).To(BeTrue())
	})

	It("rejects an unknown mode", func() {
		p := newPolicy("bad-mode", remediationv1alpha1.RemediationPolicySpec{Mode: "yolo"})
		Expect(apierrors.IsInvalid(createAndCleanup(p))).To(BeTrue())
	})

	It("rejects pr mode without gitops", func() {
		p := newPolicy("pr-no-gitops", remediationv1alpha1.RemediationPolicySpec{Mode: remediationv1alpha1.ModePR})
		err := createAndCleanup(p)
		Expect(apierrors.IsInvalid(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("gitops is required when mode is pr"))
	})

	It("rejects an increasePercent out of range", func() {
		p := newPolicy("bad-percent", remediationv1alpha1.RemediationPolicySpec{
			Remediators: &remediationv1alpha1.RemediatorsSpec{
				OOMKill: &remediationv1alpha1.OOMKillSpec{IncreasePercent: new(int32(500))},
			},
		})
		Expect(apierrors.IsInvalid(createAndCleanup(p))).To(BeTrue())
	})

	It("rejects a repository that is not owner/name", func() {
		p := newPolicy("bad-repo", remediationv1alpha1.RemediationPolicySpec{
			Mode: remediationv1alpha1.ModePR,
			GitOps: &remediationv1alpha1.GitOpsSpec{
				Repository:     "https://github.com/SamyBaouche/neuroops",
				TokenSecretRef: remediationv1alpha1.SecretKeyRef{Name: "neuroops-github"},
			},
		})
		Expect(apierrors.IsInvalid(createAndCleanup(p))).To(BeTrue())
	})

	It("accepts pr mode with gitops and fills its defaults", func() {
		p := newPolicy("pr-ok", remediationv1alpha1.RemediationPolicySpec{
			Mode: remediationv1alpha1.ModePR,
			GitOps: &remediationv1alpha1.GitOpsSpec{
				Repository:     "SamyBaouche/neuroops",
				TokenSecretRef: remediationv1alpha1.SecretKeyRef{Name: "neuroops-github"},
			},
		})
		Expect(createAndCleanup(p)).To(Succeed())
		Expect(p.Spec.GitOps.BaseBranch).To(Equal("main"))
		Expect(p.Spec.GitOps.TokenSecretRef.Key).To(Equal("token"))
	})
})

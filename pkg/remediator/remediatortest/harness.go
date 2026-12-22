// Package remediatortest is a table-driven test harness shared by every
// remediator, so each one is tested the same way.
package remediatortest

import (
	"context"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	remediationv1alpha1 "github.com/SamyBaouche/neuroops/api/v1alpha1"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
)

// Case describes one input and the expected outcome.
type Case struct {
	Name   string
	Object client.Object
	Policy remediationv1alpha1.RemediationPolicySpec

	// WantFinding is whether Detect should report a failure.
	WantFinding bool
	// WantReason, when set, must match Finding.Reason.
	WantReason string
	// WantRefused is whether Plan should refuse the fix.
	WantRefused bool
	// WantChanges, when set, must match Plan.Changes exactly.
	WantChanges []remediator.Change
	// WantReportOnly is whether the plan is a diagnosis with nothing to change.
	WantReportOnly bool
	// WantSummary, when set, must be contained in Plan.Summary.
	WantSummary string
}

// Run executes every case against the remediator: Detect, then Plan when a
// finding is expected.
func Run(t *testing.T, r remediator.Remediator, cases []Case) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			ctx := context.Background()

			f, err := r.Detect(ctx, tc.Object)
			if err != nil {
				t.Fatalf("Detect returned an error: %v", err)
			}
			if !tc.WantFinding {
				if f != nil {
					t.Fatalf("Detect found %q, want nothing", f.Reason)
				}
				return
			}
			if f == nil {
				t.Fatalf("Detect found nothing, want a finding")
			}
			if f.Remediator != r.Name() {
				t.Errorf("Finding.Remediator = %q, want %q", f.Remediator, r.Name())
			}
			if tc.WantReason != "" && f.Reason != tc.WantReason {
				t.Errorf("Finding.Reason = %q, want %q", f.Reason, tc.WantReason)
			}

			p, err := r.Plan(ctx, f, &tc.Policy)
			if err != nil {
				t.Fatalf("Plan returned an error: %v", err)
			}
			if p == nil {
				t.Fatalf("Plan returned nil")
			}
			if p.Refused != tc.WantRefused {
				t.Fatalf("Plan.Refused = %v (%s), want %v", p.Refused, p.RefusedReason, tc.WantRefused)
			}
			if p.Refused {
				if p.RefusedReason == "" {
					t.Errorf("refused plan has no RefusedReason")
				}
				if len(p.Changes) != 0 {
					t.Errorf("refused plan has %d changes, want none", len(p.Changes))
				}
				return
			}
			if p.Summary == "" {
				t.Errorf("plan has no Summary")
			}
			if p.ReportOnly != tc.WantReportOnly {
				t.Errorf("Plan.ReportOnly = %v, want %v", p.ReportOnly, tc.WantReportOnly)
			}
			if tc.WantSummary != "" && !strings.Contains(p.Summary, tc.WantSummary) {
				t.Errorf("Plan.Summary = %q, want it to contain %q", p.Summary, tc.WantSummary)
			}
			if tc.WantChanges != nil && !slices.Equal(p.Changes, tc.WantChanges) {
				t.Errorf("Plan.Changes = %+v, want %+v", p.Changes, tc.WantChanges)
			}
		})
	}
}

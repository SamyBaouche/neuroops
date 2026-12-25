package controller

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"

	"github.com/SamyBaouche/neuroops/pkg/remediator"
)

func TestCostNote(t *testing.T) {
	three := &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Replicas: new(int32(3))}}
	memory := func(from, to string) []remediator.Change {
		return []remediator.Change{{Path: "containers[api].resources.limits.memory", From: from, To: to}}
	}
	for name, tc := range map[string]struct {
		changes []remediator.Change
		d       *appsv1.Deployment
		price   float64
		want    string
	}{
		"more memory, 3 replicas": {memory("1Gi", "2Gi"), three, 0.001, "at most +2.19 USD per month"},
		"less memory":             {memory("2Gi", "1Gi"), nil, 0.001, "at most -0.73 USD per month"},
		"no price":                {memory("1Gi", "2Gi"), three, 0, ""},
		"not a quantity":          {memory("", "2Gi"), three, 0.001, ""},
		"another change":          {[]remediator.Change{{Path: "containers[api].image.tag", To: "v1"}}, three, 0.001, ""},
	} {
		got := costNote(tc.changes, tc.d, tc.price)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

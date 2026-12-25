package controller

import (
	"fmt"
	"math"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/SamyBaouche/neuroops/pkg/remediator"
)

const hoursPerMonth = 730

// costNote estimates what a memory change costs per month, for the reviewer of
// the pull request. It is empty without a price or a memory change.
func costNote(changes []remediator.Change, d *appsv1.Deployment, usdPerGiBHour float64) string {
	if usdPerGiBHour <= 0 {
		return ""
	}
	replicas := int32(1)
	if d != nil && d.Spec.Replicas != nil {
		replicas = *d.Spec.Replicas
	}
	for _, c := range changes {
		if !strings.HasSuffix(c.Path, "resources.limits.memory") {
			continue
		}
		from, errFrom := resource.ParseQuantity(c.From)
		to, errTo := resource.ParseQuantity(c.To)
		if errFrom != nil || errTo != nil {
			return ""
		}
		gib := (to.AsApproximateFloat64() - from.AsApproximateFloat64()) / (1 << 30)
		usd := gib * float64(replicas) * usdPerGiBHour * hoursPerMonth
		sign := "+"
		if usd < 0 {
			sign = "-"
		}
		return fmt.Sprintf("**Cost:** at most %s%.2f USD per month (%s to %s, %d running). "+
			"This is the price of the memory if all of it is used.", sign, math.Abs(usd), c.From, c.To, replicas)
	}
	return ""
}

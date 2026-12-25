package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"
)

// Output formats.
const (
	FormatTable = "table"
	FormatJSON  = "json"
	none        = "-"
)

// WriteIncidents prints incidents as a table or JSON.
func WriteIncidents(w io.Writer, incidents []Incident, format string, now time.Time) error {
	if format == FormatJSON {
		return writeJSON(w, incidents)
	}
	if len(incidents) == 0 {
		_, err := fmt.Fprintln(w, "No incidents. NeuroOps has not reported anything here.")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "ID\tNAMESPACE\tWORKLOAD\tREMEDIATOR\tSTATUS\tEVENTS\tLAST SEEN\tPULL REQUEST")
	for _, inc := range incidents {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%s\t%s\n", inc.ID, inc.Namespace, inc.Workload,
			inc.Remediator, inc.Status, inc.Count, Age(now, inc.LastSeen), orNone(inc.PullRequest))
	}
	return tw.Flush()
}

// WritePolicies prints policies as a table or JSON.
func WritePolicies(w io.Writer, policies []Policy, format string, now time.Time) error {
	if format == FormatJSON {
		return writeJSON(w, policies)
	}
	if len(policies) == 0 {
		_, err := fmt.Fprintln(w, "No RemediationPolicy. Create one to let NeuroOps act.")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "NAME\tMODE\tNAMESPACES\tLAST RESULT\tLAST WORKLOAD\tWHEN")
	for _, p := range policies {
		when := none
		if !p.LastTime.IsZero() {
			when = Age(now, p.LastTime) + " ago"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", p.Name, p.Mode, p.Namespaces,
			orNone(p.LastResult), orNone(p.LastWorkload), when)
	}
	return tw.Flush()
}

// Explain prints one incident: what failed, the proposed change and the
// timeline of what NeuroOps did.
func Explain(w io.Writer, inc Incident, format string, now time.Time) error {
	if format == FormatJSON {
		return writeJSON(w, inc)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Incident %s: %s in %s\n\n", inc.ID, inc.Workload, inc.Namespace)
	fmt.Fprintf(&b, "  Remediator    %s\n", inc.Remediator)
	fmt.Fprintf(&b, "  Status        %s\n", inc.Status)
	fmt.Fprintf(&b, "  Seen          %d times, first %s ago, last %s ago\n", inc.Count,
		Age(now, inc.FirstSeen), Age(now, inc.LastSeen))
	if inc.Policy != "" {
		fmt.Fprintf(&b, "  Policy        %s (mode %s)\n", inc.Policy, inc.Mode)
	}
	if inc.PullRequest != "" {
		fmt.Fprintf(&b, "  Pull request  %s\n", inc.PullRequest)
	}
	fmt.Fprintf(&b, "\nDiagnosis and proposed change\n  %s\n", inc.Summary)
	if len(inc.Advice) > 0 {
		fmt.Fprintf(&b, "\nAI advisor\n  %s\n", inc.Advice[0])
		for i, step := range inc.Advice[1:] {
			fmt.Fprintf(&b, "  %d. %s\n", i+1, step)
		}
	}
	fmt.Fprintf(&b, "\nNext step\n  %s\n", nextStep(inc))
	b.WriteString("\nTimeline\n")
	for _, e := range inc.Timeline {
		fmt.Fprintf(&b, "  %-8s %-10s %s\n", Age(now, e.Time)+" ago", e.Status, e.Message)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func nextStep(inc Incident) string {
	switch inc.Status {
	case "pr-opened":
		return "Review and merge the pull request; Argo CD deploys the fix."
	case "reported":
		return "Apply the proposed change in Git, or switch the policy to pr mode to get a pull request."
	case "diagnosed":
		return "This one needs a human (credentials, registry, missing image): see the diagnosis above."
	case "refused":
		return "A guardrail stopped the fix: check the policy caps before raising them."
	case "pr-failed":
		return "Check the operator logs and the GitHub token (Secret neuroops-github)."
	}
	return "Check the operator logs: kubectl logs -n neuroops-system deploy/neuroops"
}

// Age formats a duration the way kubectl does: 45s, 3m, 2h, 4d.
func Age(now, t time.Time) string {
	if t.IsZero() {
		return none
	}
	d := max(now.Sub(t), 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func orNone(s string) string {
	if s == "" {
		return none
	}
	return s
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

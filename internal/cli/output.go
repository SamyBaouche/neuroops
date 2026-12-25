package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Output formats.
const (
	FormatTable = "table"
	FormatJSON  = "json"
	none        = "-"
)

// WriteIncidents prints incidents as a table or JSON.
func WriteIncidents(w io.Writer, th Theme, incidents []Incident, format string, now time.Time) error {
	if format == FormatJSON {
		return writeJSON(w, incidents)
	}
	if len(incidents) == 0 {
		_, err := fmt.Fprintln(w, "No incidents. NeuroOps has not reported anything here.")
		return err
	}
	rows := [][]string{{"ID", "NAMESPACE", "WORKLOAD", "REMEDIATOR", "STATUS", "EVENTS", "LAST SEEN", "PULL REQUEST"}}
	for _, inc := range incidents {
		rows = append(rows, []string{th.accent(inc.ID), inc.Namespace, th.bold(inc.Workload), inc.Remediator,
			th.status(inc.Status), fmt.Sprint(inc.Count), Age(now, inc.LastSeen), orNone(inc.PullRequest)})
	}
	_, err := io.WriteString(w, th.table(rows))
	return err
}

// WritePolicies prints policies as a table or JSON.
func WritePolicies(w io.Writer, th Theme, policies []Policy, format string, now time.Time) error {
	if format == FormatJSON {
		return writeJSON(w, policies)
	}
	if len(policies) == 0 {
		_, err := fmt.Fprintln(w, "No RemediationPolicy. Create one to let NeuroOps act.")
		return err
	}
	rows := [][]string{{"NAME", "MODE", "NAMESPACES", "LAST RESULT", "LAST WORKLOAD", "WHEN"}}
	for _, p := range policies {
		when := none
		if !p.LastTime.IsZero() {
			when = Age(now, p.LastTime) + " ago"
		}
		last := none
		if p.LastResult != "" {
			last = th.status(p.LastResult)
		}
		rows = append(rows, []string{th.bold(p.Name), th.mode(p.Mode), p.Namespaces, last, orNone(p.LastWorkload), when})
	}
	_, err := io.WriteString(w, th.table(rows))
	return err
}

func (t Theme) mode(mode string) string {
	if mode == "pr" {
		return t.green(mode)
	}
	return t.yellow(mode)
}

// Explain prints one incident: what failed, the proposed change and the
// timeline of what NeuroOps did.
func Explain(w io.Writer, th Theme, inc Incident, format string, now time.Time) error {
	if format == FormatJSON {
		return writeJSON(w, inc)
	}
	_, err := io.WriteString(w, strings.Join(details(th, inc, now, 100), "\n")+"\n")
	return err
}

// confidenceRE reads the first line of the advice: "Cause (90% confident): ...".
var confidenceRE = regexp.MustCompile(`^Cause \((\d+)% confident\): (.*)$`)

// details renders an incident as lines of at most cols columns.
func details(th Theme, inc Incident, now time.Time, cols int) []string {
	cols = max(cols, 24)
	lines := []string{th.bold("Incident " + inc.ID), th.dim(inc.Workload + " in " + inc.Namespace), ""}
	field := func(name, value string) { lines = append(lines, th.dim(pad(name, 14))+value) }
	section := func(title, body string) {
		lines = append(lines, "", th.accent(title))
		for _, l := range wrap(body, cols-2) {
			lines = append(lines, "  "+l)
		}
	}
	field("Status", th.status(inc.Status))
	field("Remediator", inc.Remediator)
	seen := "once, " + Age(now, inc.LastSeen) + " ago"
	if inc.Count > 1 {
		seen = fmt.Sprintf("%d times, first %s ago, last %s ago", inc.Count, Age(now, inc.FirstSeen), Age(now, inc.LastSeen))
	}
	field("Seen", seen)
	if inc.Policy != "" {
		field("Policy", inc.Policy+" (mode "+inc.Mode+")")
	}
	if inc.PullRequest != "" {
		field("Pull request", inc.PullRequest)
	}

	if len(inc.Advice) > 0 {
		cause := inc.Advice[0]
		title := "AI diagnosis"
		if m := confidenceRE.FindStringSubmatch(cause); m != nil {
			cause = m[2]
			percent, _ := strconv.Atoi(m[1])
			title += "  " + th.bar(percent) + " " + m[1] + "% confident"
		}
		section(title, cause)
		for i, step := range inc.Advice[1:] {
			for j, l := range wrap(step, cols-5) {
				prefix := "     "
				if j == 0 {
					prefix = "  " + th.accent(fmt.Sprint(i+1)+".") + " "
				}
				lines = append(lines, prefix+l)
			}
		}
	}
	// The pull request has its own line above.
	section("Decision", strings.TrimPrefix(inc.Summary, "Opened "+inc.PullRequest+": "))
	section("Next step", nextStep(inc))
	lines = append(lines, "", th.accent("Timeline"))
	for _, e := range inc.Timeline {
		lines = append(lines, "  "+th.dim(pad(Age(now, e.Time)+" ago", 9))+th.status(e.Status))
		for _, l := range wrap(e.Message, cols-11) {
			lines = append(lines, strings.Repeat(" ", 11)+th.dim(l))
		}
	}
	return lines
}

// bar draws a percentage on ten columns.
func (t Theme) bar(percent int) string {
	full := min(max(percent, 0), 100) / 10
	paint := t.green
	if percent < 70 { // the operator does not propose a change below 70%
		paint = t.yellow
	}
	return paint(strings.Repeat("█", full)) + t.dim(strings.Repeat("░", 10-full))
}

func nextStep(inc Incident) string {
	switch inc.Status {
	case statusPROpened:
		return "Review and merge the pull request; Argo CD deploys the fix."
	case statusReported:
		return "Apply the proposed change in Git, or switch the policy to pr mode to get a pull request."
	case statusDiagnosed:
		if len(inc.Advice) > 1 {
			return "Follow the steps above. There is no change NeuroOps can safely propose by itself."
		}
		return "This one needs a human (credentials, registry, missing image): see the diagnosis above."
	case statusRefused:
		return "A guardrail stopped the fix: check the policy caps before raising them."
	case statusPRFailed:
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

package ai

import (
	"regexp"
	"slices"
)

const mask = "[REDACTED]"

type rule struct {
	re   *regexp.Regexp
	with string
}

// rules mask credentials before anything leaves the cluster. Order matters:
// known formats first, then generic key=value pairs.
var rules = []rule{
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(-----END [A-Z ]*PRIVATE KEY-----|$)`), mask},
	{regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`), mask},
	{regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{20,})`), mask},
	{regexp.MustCompile(`\b(sk|pk|rk)[-_][A-Za-z0-9_-]{16,}`), mask},
	{regexp.MustCompile(`\bxox[abeoprs]-[A-Za-z0-9-]{10,}`), mask},
	{regexp.MustCompile(`https://hooks\.slack\.com/services/\S+`), mask},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*`), mask},
	{regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`), "$1 " + mask},
	// Credentials in a URL: scheme://user:password@host
	{regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/\s:@"']*:[^/\s@"']+@`), "${1}" + mask + "@"},
	{regexp.MustCompile(`(?i)([a-z0-9_.-]*(?:password|passwd|pwd|secret|token|credential|(?:api|access|private)[_-]?key)` +
		`[a-z0-9_.-]*["']?\s*[:=]\s*["']?)[^\s"',;}&]+`), "${1}" + mask},
	{regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`), "[EMAIL]"},
}

var sensitiveName = regexp.MustCompile(`(?i)(password|passwd|pwd|secret|token|key|credential|auth|dsn|webhook)`)

// SensitiveName reports whether an environment variable's value must not be shown.
func SensitiveName(name string) bool { return sensitiveName.MatchString(name) }

// Redact masks credentials and email addresses in free text.
func Redact(s string) string {
	for _, r := range rules {
		s = r.re.ReplaceAllString(s, r.with)
	}
	return s
}

// redactIncident returns a copy with every free-text field redacted and bounded.
func redactIncident(in Incident) Incident {
	in.RuleResult = tail(Redact(in.RuleResult), 1000)
	in.Status = tail(Redact(in.Status), 1000)
	in.Spec = tail(Redact(in.Spec), 4000)
	in.LastChange = tail(Redact(in.LastChange), 3000)
	in.Logs = tail(Redact(in.Logs), 6000)
	in.Events = slices.Clone(in.Events)
	for i := range in.Events {
		in.Events[i] = tail(Redact(in.Events[i]), 500)
	}
	return in
}

// tail keeps the last n bytes: the end of a log holds the error.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

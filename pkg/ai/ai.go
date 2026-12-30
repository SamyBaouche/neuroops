// Package ai asks a language model to explain an incident: root cause,
// evidence, steps to fix it and, when it can, a values change.
//
// The model is an advisor, not an actor. It gets a redacted, read-only summary
// and no tools. Its answer is parsed into a fixed schema, and a proposed change
// survives only if its key and value pass an allowlist built from the
// workload's own configuration. The controller then applies the same guardrails
// as for any other plan, and a human merges the pull request.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Categories are the root-cause families the model must choose from.
var Categories = []string{
	"out_of_memory", "bad_image", "bad_configuration", "missing_configuration", "bad_probe",
	"dependency_unavailable", "insufficient_resources", "application_bug", "unknown",
}

// ErrBudget is returned, without calling the model, once the monthly cap is spent.
var ErrBudget = errors.New("monthly AI budget reached")

// Incident is the read-only context given to the model.
type Incident struct {
	Namespace  string   `json:"namespace"`
	Workload   string   `json:"workload"`
	Container  string   `json:"container"`
	Reason     string   `json:"reason"`
	RuleResult string   `json:"ruleResult"`       // what the rule-based remediator concluded
	Status     string   `json:"status"`           // container state and last termination
	Spec       string   `json:"spec"`             // failing container, as JSON
	LastChange string   `json:"lastChange"`       // diff with the previous revision
	Events     []string `json:"events,omitempty"` // recent warnings
	Logs       string   `json:"logs,omitempty"`   // last lines

	// Editable maps the Helm values keys a fix may change to their current
	// value. A change to any other key is dropped.
	Editable map[string]string `json:"editable,omitempty"`
	// KnownTags are image tags that already ran. image.tag may only go to one of them.
	KnownTags []string `json:"knownTags,omitempty"`
}

// Change is one values edit proposed by the model.
type Change struct {
	Key  string `json:"key"`
	From string `json:"-"`
	To   string `json:"to"`
}

// Advice is the model's validated answer.
type Advice struct {
	Category   string   `json:"category"`
	RootCause  string   `json:"root_cause"`
	Confidence float64  `json:"confidence"`
	Evidence   []string `json:"evidence"`
	Steps      []string `json:"steps"`
	Changes    []Change `json:"changes"`

	// Dropped lists the proposed changes the allowlist refused.
	Dropped []string `json:"-"`
	Usage   Usage    `json:"-"`
	CostUSD float64  `json:"-"`
}

// Usage is the token count of one call.
type Usage struct{ InputTokens, OutputTokens int }

// Backend sends one prompt to a model and returns its text.
type Backend interface {
	Complete(ctx context.Context, system, user string) (string, Usage, error)
}

// Advisor turns incidents into advice, within a timeout and a monthly budget.
type Advisor struct {
	Backend Backend
	// Timeout bounds one call. Zero means 30 seconds.
	Timeout time.Duration
	// ColdStart is how long an incident may wait for a self-hosted model to
	// start. Zero: do not wait.
	ColdStart time.Duration
	// InputUSD and OutputUSD are prices per million tokens.
	InputUSD, OutputUSD float64
	// MonthlyBudgetUSD stops the calls for the rest of the month. Zero means no
	// cap. The counter is in memory: an operator restart resets it.
	MonthlyBudgetUSD float64
	// Now is replaced by tests.
	Now func() time.Time

	mu    sync.Mutex
	month string
	spent float64
}

// Advise explains an incident. On ErrBudget, or any other error, the caller
// goes on without advice: the AI is never required to report a failure.
func (a *Advisor) Advise(ctx context.Context, in Incident) (*Advice, error) {
	if !a.withinBudget() {
		return nil, ErrBudget
	}
	timeout := a.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	text, usage, err := a.Backend.Complete(ctx, systemPrompt, userPrompt(redactIncident(in)))
	cost := (float64(usage.InputTokens)*a.InputUSD + float64(usage.OutputTokens)*a.OutputUSD) / 1e6
	a.spend(cost)
	if err != nil {
		return nil, fmt.Errorf("ai backend: %w", err)
	}
	advice, err := parse(text)
	if err != nil {
		return nil, fmt.Errorf("ai answer: %w", err)
	}
	advice.Usage, advice.CostUSD = usage, cost
	allowlist(advice, in)
	return advice, nil
}

func (a *Advisor) withinBudget() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.rollMonth()
	return a.MonthlyBudgetUSD <= 0 || a.spent < a.MonthlyBudgetUSD
}

func (a *Advisor) spend(usd float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.rollMonth()
	a.spent += usd
}

func (a *Advisor) rollMonth() {
	now := time.Now
	if a.Now != nil {
		now = a.Now
	}
	if m := now().UTC().Format("2006-01"); m != a.month {
		a.month, a.spent = m, 0
	}
}

const (
	maxItems = 8
	maxText  = 600
)

// parse reads the JSON object in the answer, with or without text around it,
// and rejects answers outside the schema.
func parse(text string) (*Advice, error) {
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return nil, errors.New("no JSON object")
	}
	var adv Advice
	if err := json.Unmarshal([]byte(text[start:end+1]), &adv); err != nil {
		return nil, err
	}
	adv.RootCause = clean(adv.RootCause)
	switch {
	case adv.RootCause == "":
		return nil, errors.New("empty root_cause")
	case !slices.Contains(Categories, adv.Category):
		return nil, fmt.Errorf("unknown category %q", adv.Category)
	case adv.Confidence < 0 || adv.Confidence > 1:
		return nil, fmt.Errorf("confidence %v is not between 0 and 1", adv.Confidence)
	}
	adv.Evidence, adv.Steps = cleanAll(adv.Evidence), cleanAll(adv.Steps)
	return &adv, nil
}

func cleanAll(in []string) []string {
	var out []string
	for _, s := range in {
		if s = clean(s); s != "" && len(out) < maxItems {
			out = append(out, s)
		}
	}
	return out
}

// clean keeps model text on one line, short, redacted, and unable to mention
// GitHub users or Slack channels.
func clean(s string) string {
	s = Redact(strings.Join(strings.Fields(s), " "))
	s = strings.NewReplacer("@", "(at)", "<!", "(!", "<!--", "").Replace(s)
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText]) + "..."
	}
	return s
}

// safeValue is what a values edit may contain: no spaces, quotes or YAML syntax.
var safeValue = regexp.MustCompile(`^[A-Za-z0-9/][A-Za-z0-9._/-]{0,127}$`)

func isNumber(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
}

// allowlist drops every proposed change that is not a plain new value for a key
// the workload already has.
func allowlist(adv *Advice, in Incident) {
	var kept []Change
	seen := map[string]bool{}
	for _, c := range adv.Changes {
		from, ok := in.Editable[c.Key]
		why := ""
		switch {
		case !ok:
			why = "key not editable"
		case seen[c.Key]:
			why = "key changed twice"
		case c.To == from:
			why = "no change"
		case !safeValue.MatchString(c.To):
			why = "value not allowed"
		case isNumber(from) && !isNumber(c.To):
			why = "not a number"
		case c.Key == "image.tag" && !slices.Contains(in.KnownTags, c.To):
			why = "tag never ran before"
		}
		if why != "" {
			adv.Dropped = append(adv.Dropped, clean(c.Key)+": "+why)
			continue
		}
		seen[c.Key] = true
		kept = append(kept, Change{Key: c.Key, From: from, To: c.To})
	}
	adv.Changes = kept
}

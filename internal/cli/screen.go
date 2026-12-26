package cli

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Snapshot is what the live view shows, read from the cluster at one moment.
type Snapshot struct {
	Incidents []Incident
	Policies  []Policy
	At        time.Time
	Err       error
}

// Key is a key press the live view understands.
type Key int

// Keys.
const (
	KeyNone Key = iota
	KeyUp
	KeyDown
	KeyPageUp
	KeyPageDown
	KeyTab
	KeyOpen
	KeyFilter
	KeyEnter
	KeyEscape
	KeyBackspace
	KeyQuit
	KeyText
)

// Press is a key, with its character for KeyText.
type Press struct {
	Key  Key
	Text rune
}

// Screen is the state of the live view. It knows nothing about the terminal:
// presses come in, and View returns the lines to draw.
type Screen struct {
	Theme   Theme
	Cluster string
	Scope   string

	data      Snapshot
	policies  bool // the tab: incidents or policies
	cursor    string
	scroll    int
	filter    string
	filtering bool
}

// Update replaces the data. The cursor stays on the same incident, wherever it moved.
func (s *Screen) Update(data Snapshot) {
	if data.Err != nil { // keep the last good data on screen
		s.data.Err = data.Err
		return
	}
	s.data = data
}

// Handle applies a key press. It returns the URL to open, if any, and whether to quit.
func (s *Screen) Handle(p Press) (open string, quit bool) {
	if s.filtering {
		s.typeFilter(p)
		return "", p.Key == KeyQuit
	}
	switch p.Key {
	case KeyQuit:
		return "", true
	case KeyUp:
		s.move(-1)
	case KeyDown:
		s.move(1)
	case KeyPageUp:
		s.scroll = max(s.scroll-10, 0)
	case KeyPageDown:
		s.scroll += 10 // View stops at the end
	case KeyTab:
		s.policies = !s.policies
	case KeyFilter:
		s.filtering, s.policies = true, false
	case KeyEscape:
		s.filter = ""
	case KeyOpen, KeyEnter:
		if inc, ok := s.current(); ok && !s.policies {
			return inc.PullRequest, false
		}
	case KeyText:
		switch p.Text {
		case 'q':
			return "", true
		case 'j':
			s.move(1)
		case 'k':
			s.move(-1)
		case 'o':
			return s.Handle(Press{Key: KeyOpen})
		case '/':
			return s.Handle(Press{Key: KeyFilter})
		case '1', '2':
			s.policies = p.Text == '2'
		}
	}
	return "", false
}

func (s *Screen) typeFilter(p Press) {
	switch p.Key {
	case KeyText:
		s.filter += string(p.Text)
	case KeyBackspace:
		if r := []rune(s.filter); len(r) > 0 {
			s.filter = string(r[:len(r)-1])
		}
	case KeyEscape:
		s.filter, s.filtering = "", false
	case KeyEnter:
		s.filtering = false
	}
	s.scroll = 0
}

// visible returns the incidents that match the filter.
func (s *Screen) visible() []Incident {
	if s.filter == "" {
		return s.data.Incidents
	}
	want := strings.ToLower(s.filter)
	var out []Incident
	for _, inc := range s.data.Incidents {
		text := strings.Join([]string{inc.ID, inc.Namespace, inc.Workload, inc.Remediator, inc.Status, inc.Summary}, " ")
		if strings.Contains(strings.ToLower(text), want) {
			out = append(out, inc)
		}
	}
	return out
}

// index is the row under the cursor: the first one when the incident is gone.
func (s *Screen) index(incidents []Incident) int {
	return max(slices.IndexFunc(incidents, func(i Incident) bool { return i.ID == s.cursor }), 0)
}

func (s *Screen) current() (Incident, bool) {
	incidents := s.visible()
	if len(incidents) == 0 {
		return Incident{}, false
	}
	return incidents[s.index(incidents)], true
}

func (s *Screen) move(by int) {
	incidents := s.visible()
	if len(incidents) == 0 || s.policies {
		return
	}
	i := min(max(s.index(incidents)+by, 0), len(incidents)-1)
	s.cursor, s.scroll = incidents[i].ID, 0
}

// Smallest terminal the layout supports.
const (
	minCols = 60
	minRows = 16
	// From this width, the details are next to the list instead of below it.
	sideBySide = 110
)

// View renders the screen: exactly rows lines of cols columns.
func (s *Screen) View(cols, rows int, now time.Time) []string {
	if cols < minCols || rows < minRows {
		lines := []string{fmt.Sprintf("The terminal is too small: %dx%d, at least %dx%d.", cols, rows, minCols, minRows)}
		return fit(lines, cols, rows)
	}
	body := rows - 6
	lines := slices.Concat(s.header(cols, now), s.body(cols, body, now), []string{s.footer(cols)})
	return fit(lines, cols, rows)
}

func (s *Screen) header(cols int, now time.Time) []string {
	th := s.Theme
	live := th.green("● live")
	if s.data.Err != nil {
		live = th.red("✖ " + s.data.Err.Error())
	} else if s.data.At.IsZero() {
		live = th.yellow("○ loading")
	}
	left := th.accent("◆ NeuroOps") + th.dim("  "+strings.Join(nonEmpty(s.Cluster, s.Scope), " · "))
	right := cut(live, cols/2) + th.dim("  "+now.Format("15:04:05"))
	gap := max(cols-width(left)-width(right)-2, 1)

	count := func(match func(Incident) bool) int {
		n := 0
		for _, inc := range s.data.Incidents {
			if match(inc) {
				n++
			}
		}
		return n
	}
	card := func(n int, label string, paint func(string) string) string {
		return paint(fmt.Sprintf(" %d", n)) + " " + th.dim(label) + "   "
	}
	stats := card(len(s.data.Incidents), "incidents", th.bold) +
		card(count(func(i Incident) bool { return i.Status == statusPROpened }), "pull requests", th.green) +
		card(count(func(i Incident) bool { return len(i.Advice) > 0 }), "AI diagnoses", th.blue) +
		card(count(func(i Incident) bool { return i.Status == statusRefused }), "refused by a guardrail", th.purple)

	tab := func(name string, on bool) string {
		if on {
			return th.selected(" " + name + " ")
		}
		return th.dim(" " + name + " ")
	}
	tabs := " " + tab("1 Incidents", !s.policies) + " " + tab("2 Policies", s.policies)
	if s.filter != "" || s.filtering {
		caret := ""
		if s.filtering {
			caret = "▏"
		}
		tabs += "   " + th.yellow("/"+s.filter+caret)
	}
	return []string{" " + left + strings.Repeat(" ", gap) + right, "", stats, "", tabs}
}

func (s *Screen) body(cols, rows int, now time.Time) []string {
	if s.policies {
		return s.Theme.box(namePolicies, s.policyRows(now), cols, rows)
	}
	incidents := s.visible()
	if len(incidents) == 0 {
		text := "No incidents. NeuroOps has not reported anything here."
		if s.filter != "" {
			text = "Nothing matches /" + s.filter
		}
		return s.Theme.box("Incidents", []string{"", "  " + s.Theme.dim(text)}, cols, rows)
	}
	inc := incidents[s.index(incidents)]
	title := "Details"

	if cols >= sideBySide {
		left := min(cols*2/5, 64)
		right := cols - left
		list := s.Theme.box(s.listTitle(incidents), s.listRows(incidents, left-4, rows-2, now), left, rows)
		detail := s.Theme.box(title, s.detailRows(inc, right-4, rows-2, now), right, rows)
		out := make([]string, rows)
		for i := range out {
			out[i] = list[i] + detail[i]
		}
		return out
	}
	top := min(len(incidents)+2, rows/3)
	return slices.Concat(
		s.Theme.box(s.listTitle(incidents), s.listRows(incidents, cols-4, top-2, now), cols, top),
		s.Theme.box(title, s.detailRows(inc, cols-4, rows-top-2, now), cols, rows-top))
}

func (s *Screen) listTitle(incidents []Incident) string {
	return fmt.Sprintf("Incidents %d/%d", s.index(incidents)+1, len(incidents))
}

func (s *Screen) listRows(incidents []Incident, cols, rows int, now time.Time) []string {
	selected := s.index(incidents)
	first := max(selected-rows+1, 0) // keep the cursor on screen
	name := cols - 13 - 6
	var out []string
	for i := first; i < len(incidents) && len(out) < rows; i++ {
		inc := incidents[i]
		workload := inc.Workload[strings.Index(inc.Workload, "/")+1:]
		row := pad(s.Theme.status(inc.Status), 13) + pad(workload+s.Theme.dim("  "+inc.Namespace), name-1) + " " +
			s.Theme.dim(fmt.Sprintf("%5s", Age(now, inc.LastSeen)))
		if i == selected {
			row = s.Theme.selected(row)
			if !s.Theme.Color {
				row = "> " + cut(row, cols-2)
			}
		}
		out = append(out, row)
	}
	return out
}

func (s *Screen) detailRows(inc Incident, cols, rows int, now time.Time) []string {
	lines := details(s.Theme, inc, now, cols)
	s.scroll = min(s.scroll, max(len(lines)-rows, 0))
	lines = lines[s.scroll:]
	if len(lines) > rows && rows > 0 {
		lines = append(slices.Clone(lines[:rows-1]), s.Theme.dim("↓ more (PgDn)"))
	}
	return lines
}

func (s *Screen) policyRows(now time.Time) []string {
	if len(s.data.Policies) == 0 {
		return []string{"", "  " + s.Theme.dim("No RemediationPolicy. Create one to let NeuroOps act.")}
	}
	var b strings.Builder
	_ = WritePolicies(&b, s.Theme, s.data.Policies, FormatTable, now)
	return strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
}

func (s *Screen) footer(cols int) string {
	th := s.Theme
	keys := [][2]string{{"↑↓", "move"}, {"PgUp/PgDn", "scroll"}, {"o", "open the pull request"}, {"/", "filter"},
		{"Tab", "policies"}, {"q", "quit"}}
	if s.filtering {
		keys = [][2]string{{"Enter", "keep the filter"}, {"Esc", "clear"}}
	}
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(" " + th.bold(k[0]) + " " + th.dim(k[1]) + "  ")
	}
	return cut(b.String(), cols)
}

// box draws a frame of cols x rows around lines.
func (t Theme) box(title string, lines []string, cols, rows int) []string {
	inner := cols - 4
	out := []string{t.dim("╭─ ") + t.bold(title) + t.dim(" "+strings.Repeat("─", max(cols-5-width(title), 0))+"╮")}
	for i := range rows - 2 {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		out = append(out, t.dim("│")+" "+pad(line, inner)+" "+t.dim("│"))
	}
	return append(out, t.dim("╰"+strings.Repeat("─", cols-2)+"╯"))
}

// fit returns exactly rows lines of cols columns.
func fit(lines []string, cols, rows int) []string {
	out := make([]string, rows)
	for i := range out {
		if i < len(lines) {
			out[i] = pad(lines[i], cols)
		} else {
			out[i] = strings.Repeat(" ", cols)
		}
	}
	return out
}

func nonEmpty(parts ...string) []string {
	return slices.DeleteFunc(parts, func(p string) bool { return p == "" })
}

// ParseKeys turns the bytes of a terminal in raw mode into presses.
func ParseKeys(in []byte) []Press {
	sequences := []struct {
		seq string
		key Key
	}{
		{"\033[A", KeyUp}, {"\033OA", KeyUp}, {"\033[B", KeyDown}, {"\033OB", KeyDown},
		{"\033[5~", KeyPageUp}, {"\033[6~", KeyPageDown}, {"\t", KeyTab}, {"\r", KeyEnter}, {"\n", KeyEnter},
		{"\x7f", KeyBackspace}, {"\b", KeyBackspace}, {"\x03", KeyQuit},
	}
	var out []Press
	s := string(in)
next:
	for s != "" {
		for _, q := range sequences {
			if rest, ok := strings.CutPrefix(s, q.seq); ok {
				out, s = append(out, Press{Key: q.key}), rest
				continue next
			}
		}
		if s[0] == '\033' {
			if len(s) == 1 {
				out = append(out, Press{Key: KeyEscape})
			}
			return out // an unknown sequence: ignore the rest
		}
		r := []rune(s)[0]
		s = s[len(string(r)):]
		if r >= ' ' {
			out = append(out, Press{Key: KeyText, Text: r})
		}
	}
	return out
}

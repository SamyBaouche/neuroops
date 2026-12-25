package cli

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Theme paints text for a terminal. The zero value prints plain text, for
// pipes, files and NO_COLOR.
type Theme struct{ Color bool }

func (t Theme) paint(code, s string) string {
	if !t.Color || s == "" {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

func (t Theme) bold(s string) string   { return t.paint("1", s) }
func (t Theme) dim(s string) string    { return t.paint("38;5;245", s) }
func (t Theme) accent(s string) string { return t.paint("1;38;5;45", s) }
func (t Theme) green(s string) string  { return t.paint("38;5;42", s) }
func (t Theme) yellow(s string) string { return t.paint("38;5;220", s) }
func (t Theme) red(s string) string    { return t.paint("38;5;203", s) }
func (t Theme) blue(s string) string   { return t.paint("38;5;75", s) }
func (t Theme) purple(s string) string { return t.paint("38;5;141", s) }

// selected highlights the current row over its whole width.
func (t Theme) selected(s string) string { return t.paint("1;48;5;24;38;5;231", plain(s)) }

// status paints a status in its color, with a mark that also works without color.
func (t Theme) status(status string) string {
	switch status {
	case statusPROpened:
		return t.green("● " + status)
	case statusReported:
		return t.yellow("● " + status)
	case statusDiagnosed:
		return t.blue("● " + status)
	case statusRefused:
		return t.purple("◆ " + status)
	case statusPRFailed:
		return t.red("✖ " + status)
	}
	return status
}

var ansiRE = regexp.MustCompile("\033\\[[0-9;]*m")

// plain removes the colors.
func plain(s string) string { return ansiRE.ReplaceAllString(s, "") }

// width is the number of columns s takes. Every symbol used here is one column.
func width(s string) int { return utf8.RuneCountInString(plain(s)) }

// pad fills s with spaces up to n columns, or cuts it with an ellipsis.
func pad(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if w := width(s); w <= n {
		return s + strings.Repeat(" ", n-w)
	}
	return cut(s, n-1) + "…"
}

// cut keeps the first n columns, with the colors that apply to them.
func cut(s string, n int) string {
	var b strings.Builder
	painted := false
	for i := 0; i < len(s) && n > 0; {
		if loc := ansiRE.FindStringIndex(s[i:]); loc != nil && loc[0] == 0 {
			b.WriteString(s[i : i+loc[1]])
			painted = s[i:i+loc[1]] != "\033[0m"
			i += loc[1]
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		b.WriteRune(r)
		i += size
		n--
	}
	if painted {
		b.WriteString("\033[0m")
	}
	return b.String()
}

// wrap breaks plain text into lines of at most n columns, between words.
func wrap(s string, n int) []string {
	n = max(n, 10)
	var lines []string
	line := ""
	for _, word := range strings.Fields(s) {
		for width(word) > n { // a long path or URL
			if line != "" {
				lines, line = append(lines, line), ""
			}
			lines = append(lines, cut(word, n))
			word = string([]rune(word)[n:])
		}
		switch {
		case line == "":
			line = word
		case width(line)+1+width(word) <= n:
			line += " " + word
		default:
			lines, line = append(lines, line), word
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

// table aligns rows that may contain colors. The first row is the header.
func (t Theme) table(rows [][]string) string {
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = max(widths[i], width(cell))
		}
	}
	var b strings.Builder
	for r, row := range rows {
		for i, cell := range row {
			if r == 0 {
				cell = t.dim(cell)
			}
			if i < len(row)-1 {
				cell = pad(cell, widths[i]) + "  "
			}
			b.WriteString(cell)
		}
		b.WriteString("\n")
	}
	return b.String()
}

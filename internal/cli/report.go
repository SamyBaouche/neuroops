package cli

import (
	"fmt"
	"strings"
	"time"
)

const reportCols = 96

// segment is one part of the timeline.
type segment struct {
	Label string
	Took  time.Duration
	Paint func(string) string
}

// timeline draws who took how long, to scale, and its legend. Every part stays
// visible: at least two columns.
func timeline(segments []segment, cols int) []string {
	var total time.Duration
	for _, s := range segments {
		total += max(s.Took, 0)
	}
	if total == 0 {
		return nil
	}
	left := cols
	var bar, legend strings.Builder
	for i, s := range segments {
		n := max(int(int64(cols)*int64(max(s.Took, 0))/int64(total)), 2)
		n = min(n, left-2*(len(segments)-1-i))
		if i == len(segments)-1 {
			n = left
		}
		left -= n
		bar.WriteString(s.Paint(strings.Repeat("━", max(n, 0))))
		legend.WriteString(s.Paint("━ ") + s.Label + " " + seconds(s.Took) + "    ")
	}
	return []string{bar.String(), strings.TrimRight(legend.String(), " ")}
}

// reportCard frames the result of a run: the headline, the facts, the timeline.
func reportCard(th Theme, headline string, rows [][2]string, segments []segment, cols int) string {
	inner := cols - 4
	lines := []string{"", headline, ""}
	for _, row := range rows {
		for i, line := range wrap(row[1], inner-14) {
			name := ""
			if i == 0 {
				name = th.dim(row[0])
			}
			lines = append(lines, pad(name, 14)+line)
		}
	}
	if bar := timeline(segments, inner); bar != nil {
		lines = append(append(lines, ""), bar...)
	}
	lines = append(lines, "")
	return strings.Join(th.box("Report", lines, cols, len(lines)+2), "\n") + "\n"
}

func seconds(d time.Duration) string {
	if d > 0 && d < time.Second {
		return "under 1 s"
	}
	return fmt.Sprintf("%d s", int(d.Round(time.Second).Seconds()))
}

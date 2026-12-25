package cli

import (
	"io"
	"strings"
)

// Command is one line of the home screen.
type Command struct{ Group, Name, Short string }

var logo = []string{
	"███╗   ██╗███████╗██╗   ██╗██████╗  ██████╗  ██████╗ ██████╗ ███████╗",
	"████╗  ██║██╔════╝██║   ██║██╔══██╗██╔═══██╗██╔═══██╗██╔══██╗██╔════╝",
	"██╔██╗ ██║█████╗  ██║   ██║██████╔╝██║   ██║██║   ██║██████╔╝███████╗",
	"██║╚██╗██║██╔══╝  ██║   ██║██╔══██╗██║   ██║██║   ██║██╔═══╝ ╚════██║",
	"██║ ╚████║███████╗╚██████╔╝██║  ██║╚██████╔╝╚██████╔╝██║     ███████║",
	"╚═╝  ╚═══╝╚══════╝ ╚═════╝ ╚═╝  ╚═╝ ╚═════╝  ╚═════╝ ╚═╝     ╚══════╝",
}

// logoBlues goes from light to deep blue, one color per line of the logo.
var logoBlues = []string{"1;38;5;81", "1;38;5;75", "1;38;5;39", "1;38;5;33", "1;38;5;27", "1;38;5;27"}

// Home prints the logo and every command. cols is the width of the terminal.
func Home(w io.Writer, th Theme, version string, commands []Command, cols int) error {
	var b strings.Builder
	b.WriteString("\n")
	if cols >= width(logo[0])+4 {
		for i, line := range logo {
			b.WriteString("  " + th.paint(logoBlues[i], line) + "\n")
		}
		b.WriteString("\n  " + th.bold("Find what broke, explain it, propose the fix.") + th.dim("  "+version) + "\n")
	} else {
		b.WriteString("  " + th.accent("◆ NeuroOps") + th.dim("  "+version) + "\n")
	}

	names := width("--context <name>")
	for _, c := range commands {
		names = max(names, width(c.Name))
	}
	group := ""
	for _, c := range commands {
		if c.Group != group {
			group = c.Group
			b.WriteString("\n  " + th.accent(group) + "\n")
		}
		for i, line := range wrap(c.Short, min(cols, 100)-names-8) {
			name := ""
			if i == 0 {
				name = th.blue(c.Name)
			}
			b.WriteString("    " + pad(name, names) + "   " + line + "\n")
		}
	}

	b.WriteString("\n  " + th.accent("Options") + "\n")
	for _, o := range [][2]string{
		{"-A", "every namespace"}, {"-n <name>", "one namespace"}, {"-o json", "for scripts"},
		{"--context <name>", "another cluster"},
	} {
		b.WriteString("    " + pad(th.blue(o[0]), names) + "   " + o[1] + "\n")
	}
	b.WriteString("\n  " + th.dim("First time? Start with ") + th.bold("kubectl neuroops doctor") +
		th.dim(", then ") + th.bold("demo") + th.dim(".") + "\n  " +
		th.dim("Details of a command: kubectl neuroops <command> --help") + "\n\n")
	_, err := io.WriteString(w, b.String())
	return err
}

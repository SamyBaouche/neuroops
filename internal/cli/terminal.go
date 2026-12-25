package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"golang.org/x/term"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// IsTerminal reports whether f is an interactive terminal.
func IsTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }

// Columns is the width of the terminal, 100 when f is not one.
func Columns(f *os.File) int {
	if cols, _, err := term.GetSize(int(f.Fd())); err == nil && cols > 0 {
		return cols
	}
	return 100
}

// ThemeFor returns colors for a terminal, and plain text for anything else.
func ThemeFor(f *os.File) Theme {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" || !IsTerminal(f) {
		return Theme{}
	}
	enableColors(f)
	return Theme{Color: true}
}

// Load reads everything the live view shows.
func Load(ctx context.Context, c client.Reader, namespace string) Snapshot {
	snap := Snapshot{At: time.Now()}
	if snap.Incidents, snap.Err = LoadIncidents(ctx, c, namespace); snap.Err != nil {
		return snap
	}
	snap.Policies, snap.Err = LoadPolicies(ctx, c)
	return snap
}

// Terminal sequences: the alternate screen keeps the user's shell history intact.
const (
	enterScreen = "\033[?1049h\033[?25l\033[2J"
	leaveScreen = "\033[?25h\033[?1049l"
	cursorHome  = "\033[H"
)

// Run shows the live view until the user quits or ctx ends.
func Run(ctx context.Context, s *Screen, c client.Reader, namespace string, interval time.Duration) error {
	in, out := os.Stdin, os.Stdout
	if !IsTerminal(in) || !IsTerminal(out) {
		return errors.New("the live view needs a terminal: use \"incidents\" in scripts")
	}
	state, err := term.MakeRaw(int(in.Fd()))
	if err != nil {
		return err
	}
	defer func() {
		_, _ = out.WriteString(leaveScreen)
		_ = term.Restore(int(in.Fd()), state)
	}()
	if _, err := out.WriteString(enterScreen); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	snapshots := make(chan Snapshot)
	go poll(ctx, c, namespace, interval, snapshots)
	presses := make(chan []Press)
	go readKeys(ctx, in, presses)
	clock := time.NewTicker(time.Second) // the clock, the ages, and a resized window
	defer clock.Stop()

	last := ""
	for {
		cols, rows, err := term.GetSize(int(out.Fd()))
		if err != nil {
			return err
		}
		if frame := strings.Join(s.View(cols, rows, time.Now()), "\r\n"); frame != last {
			if _, err := out.WriteString(cursorHome + frame); err != nil {
				return err
			}
			last = frame
		}
		select {
		case <-ctx.Done():
			return nil
		case <-clock.C:
		case snap := <-snapshots:
			s.Update(snap)
		case keys, ok := <-presses:
			if !ok {
				return nil
			}
			for _, k := range keys {
				url, quit := s.Handle(k)
				if quit {
					return nil
				}
				if url != "" {
					_ = openURL(ctx, url)
				}
			}
		}
	}
}

func poll(ctx context.Context, c client.Reader, namespace string, interval time.Duration, to chan<- Snapshot) {
	for {
		select {
		case to <- Load(ctx, c, namespace):
		case <-ctx.Done():
			return
		}
		select {
		case <-time.After(interval):
		case <-ctx.Done():
			return
		}
	}
}

func readKeys(ctx context.Context, in *os.File, to chan<- []Press) {
	defer close(to)
	buf := make([]byte, 64)
	for {
		n, err := in.Read(buf)
		if err != nil {
			return
		}
		select {
		case to <- ParseKeys(buf[:n]):
		case <-ctx.Done():
			return
		}
	}
}

// openURL opens a pull request in the browser. The URL comes from an event, and
// prURLRE only lets https://github.com/.../pull/N through.
func openURL(ctx context.Context, url string) error {
	name, args := "xdg-open", []string{url}
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		name, args = "rundll32", []string{"url.dll,FileProtocolHandler", url}
	}
	return exec.CommandContext(ctx, name, args...).Start()
}

package cli

import (
	"context"
	"fmt"
	"io"
	"time"
)

// Steps prints the progress of a long command, one line per step.
type Steps struct {
	W     io.Writer
	Theme Theme
}

var spinner = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

// Done prints a finished step.
func (s Steps) Done(format string, args ...any) {
	_, _ = fmt.Fprintln(s.W, s.Theme.green("✔")+" "+fmt.Sprintf(format, args...))
}

// Wait polls until done returns true, with a spinner and the elapsed time.
func (s Steps) Wait(ctx context.Context, what string, timeout time.Duration, done func() (bool, error)) error {
	start := time.Now()
	if !s.Theme.Color {
		_, _ = fmt.Fprintln(s.W, "- "+what)
	}
	for i := 0; ; i++ {
		if i%8 == 0 { // about once per second
			ok, err := done()
			if ok || err != nil {
				s.clear()
				return err
			}
		}
		if time.Since(start) > timeout {
			s.clear()
			return fmt.Errorf("%s: nothing after %s", what, timeout)
		}
		if s.Theme.Color {
			_, _ = fmt.Fprintf(s.W, "\r%s %s %s ", s.Theme.accent(string(spinner[i%len(spinner)])), what,
				s.Theme.dim(Age(time.Now(), start)))
		}
		select {
		case <-ctx.Done():
			s.clear()
			return ctx.Err()
		case <-time.After(120 * time.Millisecond):
		}
	}
}

func (s Steps) clear() {
	if s.Theme.Color {
		_, _ = fmt.Fprint(s.W, "\r\033[K")
	}
}

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableColors turns on ANSI sequences, which older Windows consoles need.
func enableColors(f *os.File) {
	var mode uint32
	h := windows.Handle(f.Fd())
	if windows.GetConsoleMode(h, &mode) == nil {
		_ = windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
	}
}

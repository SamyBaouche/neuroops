//go:build !windows

package cli

import "os"

// enableColors has nothing to do: these terminals support ANSI sequences.
func enableColors(*os.File) {}

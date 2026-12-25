// Package safeexec starts programs whose arguments may be file names.
//
// On Windows many tools are batch files (code.cmd, npm.cmd). Windows runs those through
// cmd.exe, which reads the arguments again with its own rules: a file called
// "a&calc.txt" would run calc. This package quotes arguments for cmd.exe, so they reach
// the program as they are. On other systems it is os/exec.
package safeexec

import (
	"context"
	"os/exec"
)

// Command is exec.Command, safe for batch files.
func Command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	quoteForBatch(cmd)
	return cmd
}

// CommandContext is exec.CommandContext, safe for batch files.
func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	quoteForBatch(cmd)
	return cmd
}

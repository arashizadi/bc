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
	"time"
)

// Command is exec.Command, safe for batch files.
func Command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	quoteForBatch(cmd)
	return cmd
}

// CommandContext is exec.CommandContext, safe for batch files. A helper that the program
// leaves behind (a kubectl login plugin, an ssh master) cannot keep the caller waiting for
// the end of its output: see exec.Cmd.WaitDelay.
func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 3 * time.Second
	quoteForBatch(cmd)
	return cmd
}

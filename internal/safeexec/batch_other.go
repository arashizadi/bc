//go:build !windows

package safeexec

import "os/exec"

func quoteForBatch(*exec.Cmd) {}

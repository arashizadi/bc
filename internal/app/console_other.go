//go:build !windows

package app

import "os/exec"

func ownConsole(*exec.Cmd) {}

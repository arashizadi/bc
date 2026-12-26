//go:build !windows

package app

// startFolder returns the folder to show first.
func startFolder(wd, _ string) string { return wd }

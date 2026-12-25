//go:build !windows

package ops

import "path/filepath"

func resolvePath(p string) (string, error) { return filepath.EvalSymlinks(p) }

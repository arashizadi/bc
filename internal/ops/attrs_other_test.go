//go:build !windows

package ops

import "testing"

func setHidden(t *testing.T, _ string)     { t.Helper() }
func isHidden(t *testing.T, _ string) bool { t.Helper(); return true }

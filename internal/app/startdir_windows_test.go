//go:build windows

package app

import (
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestStartFolder(t *testing.T) {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	home, other := t.TempDir(), t.TempDir()
	for _, c := range []struct {
		name, wd string
		own      bool
		want     string
	}{
		{"start menu", sys, true, home},
		{"start menu, other case", strings.ToUpper(sys), true, home},
		{"shell in System32", sys, false, sys},
		{"shortcut with a folder", other, true, other},
		{"shell", other, false, other},
	} {
		if got := chooseStartFolder(c.wd, home, c.own); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if got := chooseStartFolder(sys, home+`\missing`, true); got != sys {
		t.Errorf("without a home folder: %q", got)
	}
}

//go:build windows

package safeexec

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

var errBatchArgument = errors.New("a batch file cannot be given text with line breaks")

// quoteForBatch replaces the command line of a batch file with one that cmd.exe passes on
// unchanged.
func quoteForBatch(cmd *exec.Cmd) {
	switch strings.ToLower(filepath.Ext(cmd.Path)) {
	case ".cmd", ".bat":
	default:
		return
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		cmd.Err = err
		return
	}
	var b strings.Builder
	// /d: no AutoRun commands. /v:off: "!" is not special. The outer quotes are dropped by
	// cmd.exe, which leaves the inner ones alone.
	b.WriteString(`cmd.exe /d /e:on /v:off /c "`)
	b.WriteString(quoteArg(cmd.Path, true))
	for _, a := range cmd.Args[1:] {
		if strings.ContainsAny(a, "\r\n\x00") {
			cmd.Err = errBatchArgument
			return
		}
		b.WriteByte(' ')
		b.WriteString(quoteArg(a, false))
	}
	b.WriteByte('"')
	cmd.Path = filepath.Join(system, "cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: b.String()}
}

const plainChars = `#$*+-./:?@\_`

func quoteArg(a string, always bool) string {
	quote := always || a == "" || strings.HasSuffix(a, `\`) || strings.ContainsFunc(a, func(r rune) bool {
		return r > 127 || !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(plainChars, r))
	})
	if !quote {
		return a
	}
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for _, r := range a {
		switch r {
		case '\\':
			slashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, slashes)) // twice as many before a quote
			b.WriteByte('"')                            // "" is a quote for cmd.exe and for C programs
			slashes = 0
		default:
			slashes = 0
		}
		if r == '%' {
			b.WriteString(`%%cd:~,%`) // expands to a single %, whatever variables exist
			continue
		}
		b.WriteRune(r)
	}
	b.WriteString(strings.Repeat(`\`, slashes))
	b.WriteByte('"')
	return b.String()
}

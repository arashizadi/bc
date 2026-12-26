package app

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/atomicfile"
	"github.com/spf13/cobra"
)

// cd-on-exit: "bc --cwd-file F" writes the active pane's folder to F when bc quits, and
// the wrapper printed by "bc shell-init" changes the shell's directory to it. While bc runs
// it also reports its folder to the terminal (OSC 7, and OSC 9;9 in Windows Terminal), so
// a new tab or split opens where bc is.

// writeCwdFile records the active local folder for the shell wrapper.
func (m *model) writeCwdFile() {
	if m.cfg.CwdFile == "" {
		return
	}
	dir := m.active().Path
	if !filepath.IsAbs(dir) {
		return // remote or virtual folders cannot be a shell's directory
	}
	_ = atomicfile.WriteFile(m.cfg.CwdFile, []byte(dir), 0o600)
}

// cwdReportCmd tells the terminal the active folder after it changed.
func (m *model) cwdReportCmd() tea.Cmd {
	dir := m.active().Path
	if dir == m.reportedCwd || !filepath.IsAbs(dir) || !m.cfg.ReportsCwd() {
		return nil
	}
	m.reportedCwd = dir
	return tea.Raw(cwdSequence(dir, inWindowsTerminal()))
}

// cwdSequence is OSC 7 with a file:// URL, plus OSC 9;9 (Windows Terminal's form).
func cwdSequence(dir string, windowsTerminal bool) string {
	host, _ := os.Hostname()
	u := url.URL{Scheme: "file", Host: host, Path: filepath.ToSlash(dir)}
	if runtime.GOOS == "windows" {
		u.Path = "/" + u.Path
	}
	seq := "\x1b]7;" + u.String() + "\x1b\\"
	if windowsTerminal {
		seq += "\x1b]9;9;" + dir + "\x1b\\"
	}
	return seq
}

// shellWrappers are the cd-on-exit functions for each shell; %[1]s is the function name
// and %[2]s the quoted path of this bc binary.
var shellWrappers = map[string]string{
	"pwsh": `function %[1]s {
    $f = New-TemporaryFile
    try {
        & %[2]s --cwd-file $f.FullName @args
        $d = (Get-Content -LiteralPath $f.FullName -Raw -Encoding UTF8)
        if ($d -and (Test-Path -LiteralPath $d.Trim())) { Set-Location -LiteralPath $d.Trim() }
    } finally {
        Remove-Item -LiteralPath $f.FullName -ErrorAction SilentlyContinue
    }
}
`,
	"bash": `%[1]s() {
    local f d
    f="$(mktemp)" || return
    %[2]s --cwd-file "$f" "$@"
    d="$(cat -- "$f")"
    rm -f -- "$f"
    if [ -n "$d" ] && [ "$d" != "$PWD" ]; then cd -- "$d"; fi
}
`,
	"fish": `function %[1]s
    set -l f (mktemp)
    %[2]s --cwd-file $f $argv
    set -l d (cat -- $f)
    rm -f -- $f
    if test -n "$d"; and test "$d" != "$PWD"
        cd -- $d
    end
end
`,
}

func newShellInitCmd() *cobra.Command {
	name := "bcd"
	c := &cobra.Command{
		Use:   "shell-init {pwsh|bash|zsh|fish}",
		Short: "Print a shell function that opens bc and changes to its last folder on exit",
		Long: "Add the output to your shell profile, for example:\n" +
			"  PowerShell:  bc shell-init pwsh | Out-String | Invoke-Expression   (in $PROFILE)\n" +
			"  bash/zsh:    eval \"$(bc shell-init bash)\"   (in ~/.bashrc or ~/.zshrc)\n" +
			"  fish:        bc shell-init fish | source   (in config.fish)\n" +
			"The function is called bcd by default (--name changes it), because bc is also the\n" +
			"name of the Unix calculator.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			shell := strings.ToLower(args[0])
			switch shell {
			case "zsh", "sh":
				shell = "bash"
			case "powershell", "pwsh.exe":
				shell = "pwsh"
			}
			tpl, ok := shellWrappers[shell]
			if !ok {
				return fmt.Errorf("unknown shell %q (supported: pwsh, bash, zsh, fish)", args[0])
			}
			exe, err := os.Executable()
			if err != nil {
				exe = "bc"
			}
			quoted := "'" + strings.ReplaceAll(exe, "'", `'\''`) + "'"
			if shell == "pwsh" {
				quoted = "'" + strings.ReplaceAll(exe, "'", "''") + "'"
			}
			fmt.Fprintf(cmd.OutOrStdout(), tpl, name, quoted)
			return nil
		},
	}
	c.Flags().StringVar(&name, "name", name, "name of the shell function")
	return c
}

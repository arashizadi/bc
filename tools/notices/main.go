// Command notices writes the licenses of every module in the bc binary to standard output.
// They ask to be passed on with it, so releases contain the result:
//
//	go run ./tools/notices > THIRD_PARTY_NOTICES.txt
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

type module struct{ path, version, dir string }

var licenseFile = regexp.MustCompile(`(?i)^(licen[sc]e|copying|notice)([.-].*)?$`)

func main() {
	out := bufio.NewWriter(os.Stdout)
	err := write(out)
	if err == nil {
		err = out.Flush()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

func write(out io.Writer) error {
	mods, err := modules()
	if err != nil {
		return err
	}
	fmt.Fprint(out, "Bold Commander is free software under the GNU General Public License, version 3 or later\n"+
		"(see LICENSE). It contains the software below, each under its own license.\n")
	for _, m := range mods {
		if err := writeModule(out, m); err != nil {
			return err
		}
	}
	return nil
}

func writeModule(out io.Writer, m module) error {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return err
	}
	found := false
	for _, e := range entries {
		if e.IsDir() || !licenseFile.MatchString(e.Name()) {
			continue
		}
		text, err := os.ReadFile(filepath.Join(m.dir, e.Name()))
		if err != nil {
			return err
		}
		found = true
		clean := strings.TrimSpace(strings.ReplaceAll(string(text), "\r\n", "\n"))
		fmt.Fprintf(out, "\n%s\n%s %s (%s)\n\n%s\n", strings.Repeat("=", 80), m.path, m.version, e.Name(), clean)
	}
	if !found {
		return fmt.Errorf("%s has no license file; find out its license before releasing", m.path)
	}
	return nil
}

// modules lists what the released binaries are built from, on every system.
func modules() ([]module, error) {
	seen := map[string]module{"go": {"Go standard library", runtime.Version(), ""}}
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return nil, err
	}
	std := seen["go"]
	std.dir = strings.TrimSpace(string(root))
	seen["go"] = std
	for _, goos := range []string{"windows", "linux", "darwin"} {
		cmd := exec.Command("go", "list", "-deps", "-f",
			"{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}", "./cmd/bc")
		cmd.Env = append(cmd.Environ(), "GOOS="+goos, "GOARCH=amd64", "CGO_ENABLED=0")
		list, err := cmd.Output()
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				err = fmt.Errorf("%w: %s", err, exit.Stderr)
			}
			return nil, fmt.Errorf("go list (%s): %w", goos, err)
		}
		for line := range strings.Lines(string(list)) {
			if f := strings.Split(strings.TrimSpace(line), "\t"); len(f) == 3 {
				seen[f[0]] = module{f[0], f[1], f[2]}
			}
		}
	}
	mods := make([]module, 0, len(seen))
	for _, m := range seen {
		mods = append(mods, m)
	}
	slices.SortFunc(mods, func(a, b module) int { return strings.Compare(a.path, b.path) })
	return mods, nil
}

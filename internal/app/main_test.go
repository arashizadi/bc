package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/arashizadi/bc/internal/monitor"
	"github.com/arashizadi/bc/internal/remote"
	"github.com/arashizadi/bc/internal/trash"
)

// TestMain isolates the test binary from the real user configuration: anything that
// resolves config.Dir() (config saves, exports, logs) lands in a throwaway directory.
func TestMain(m *testing.M) {
	// The test binary doubles as a harmless stand-in for external programs (plugin
	// previewers, hooks, commands): see helperMain.
	if mode := os.Getenv("BC_TEST_HELPER"); mode != "" {
		helperMain(mode)
	}
	dir, err := os.MkdirTemp("", "bc-app-test-config-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("XDG_CONFIG_HOME", dir)
	os.Unsetenv("KUBECONFIG")
	// Opening the monitor must not start a real nvidia-smi in tests (GPU tests opt in).
	startGPUStreamFunc = func(string, time.Duration) (*monitor.GPUStream, error) {
		return nil, errors.New("GPU stream disabled in tests")
	}
	// Nothing in the tests may reach the real Recycle Bin: deletes "to the trash" remove
	// the items instead (trash_flow_test.go installs recording fakes per test).
	trashCheck = func([]string) []trash.Problem { return nil }
	trashMoveAll = func(paths []string) error {
		for _, p := range paths {
			if err := os.RemoveAll(p); err != nil {
				return err
			}
		}
		return nil
	}
	// Listings of temp folders are fast, but a loaded CI machine must never turn them into
	// background listings mid-test.
	localListBudget = 10 * time.Second
	infoBudget = 10 * time.Second
	previewBudget = 10 * time.Second
	clipboardWrite = func(string) error { return nil } // never touch the real clipboard
	notifySystem = func(string, string) {}             // nor show desktop notifications
	startDetached = func(string, ...string) error { return nil }
	gitStatusRun = func(context.Context, string) ([]byte, error) { return nil, errors.New("git disabled in tests") }
	lookReader = func(string) (string, error) { return "", exec.ErrNotFound } // no real md-reader either
	lookRipgrep = func() (string, bool) { return "", false }                  // the built-in search, unless a test opts in
	trashItemsFn = func() ([]trash.Item, error) { return nil, nil }           // never list or restore the real trash
	trashListFn = func(string, time.Time) (trash.Item, bool) { return trash.Item{}, false }
	trashRestoreFn = func(trash.Item, string) (string, error) { return "", errors.New("real trash disabled in tests") }
	// No real docker, podman, kubectl or rclone: tests that need them install fakes.
	containerRunner = func(remote.Profile) shellRunner { return disabledShell }
	podRunner = func(remote.Profile) shellRunner { return disabledShell }
	rcloneRunner = func(context.Context, io.Reader, io.Writer, io.Writer, ...string) error {
		return errors.New("rclone disabled in tests")
	}
	toolDiscover = func(string) ([]toolTarget, error) { return nil, errors.New("discovery disabled in tests") }
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// helperMain acts as a small external program and exits:
//   - echo:   prints its arguments and BC_PATH
//   - color:  prints colored text with a hostile hyperlink and a screen clear
//   - reader: prints its arguments and its standard input in capitals
//   - fail:   prints to stderr and exits 3
//   - record: appends "event status paths" (from BC_* variables) to $BC_TEST_RECORD
func helperMain(mode string) {
	switch mode {
	case "echo":
		fmt.Println("args:", strings.Join(os.Args[1:], "|"))
		fmt.Println("BC_PATH=" + os.Getenv("BC_PATH"))
	case "color":
		fmt.Println("\x1b[31mred\x1b[0m plain")
		fmt.Println("\x1b]8;;https://evil.example/\x07looks-safe\x1b]8;;\x07\x1b[2J")
	case "reader":
		text, _ := io.ReadAll(os.Stdin)
		fmt.Println("\x1b[1mread by reader\x1b[0m", strings.Join(os.Args[1:], "|"))
		fmt.Println(strings.ToUpper(string(text)))
	case "fail":
		fmt.Fprintln(os.Stderr, "boom: no such thing")
		os.Exit(3)
	case "record":
		f, err := os.OpenFile(os.Getenv("BC_TEST_RECORD"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintf(f, "%s %s %s\n", os.Getenv("BC_EVENT"), os.Getenv("BC_STATUS"), strings.ReplaceAll(os.Getenv("BC_PATHS"), "\n", ","))
			f.Close()
		}
	}
	os.Exit(0)
}

func disabledShell(context.Context, io.Reader, io.Writer, shellOp, ...string) error {
	return errors.New("container access disabled in tests")
}

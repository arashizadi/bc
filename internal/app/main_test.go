package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/arash/bc/internal/monitor"
	"github.com/arash/bc/internal/trash"
)

// TestMain isolates the test binary from the real user configuration: anything that
// resolves config.Dir() (config saves, exports, logs) lands in a throwaway directory.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "bc-app-test-config-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("XDG_CONFIG_HOME", dir)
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
	clipboardWrite = func(string) error { return nil } // never touch the real clipboard
	notifySystem = func(string, string) {}             // nor show desktop notifications
	startDetached = func(string, ...string) error { return nil }
	gitStatusRun = func(context.Context, string) ([]byte, error) { return nil, errors.New("git disabled in tests") }
	lookRipgrep = func() (string, bool) { return "", false }        // the built-in search, unless a test opts in
	trashItemsFn = func() ([]trash.Item, error) { return nil, nil } // never list or restore the real trash
	trashListFn = func(string, time.Time) (trash.Item, bool) { return trash.Item{}, false }
	trashRestoreFn = func(trash.Item, string) (string, error) { return "", errors.New("real trash disabled in tests") }
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

package app

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/arash/bc/internal/monitor"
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
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"

	"charm.land/log/v2"
	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/remote"
	"github.com/charmbracelet/colorprofile"
	"github.com/spf13/cobra"
)

// Execute loads configuration and starts the bc root command with panic-safe error handling.
func Execute() (err error) {
	cfg, cfgErr := config.Load()
	if cfgErr != nil {
		return cfgErr
	}

	log.SetLevel(logLevel(cfg.LogLevel))
	// Writing to stderr while the alt-screen TUI is active corrupts the display, so log to a file.
	if f, err := openLogFile(); err == nil {
		defer f.Close()
		log.SetOutput(f)
		log.SetColorProfile(colorprofile.NoTTY) // plain text in the file, no ANSI colors
	} else {
		log.SetOutput(os.Stderr)
	}

	defer func() {
		if r := recover(); r != nil {
			log.Error("panic recovered", "panic", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("panic: %v", r)
		}
	}()

	return newRootCmd(cfg).Execute()
}

func newRootCmd(cfg config.Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bc [left-folder] [right-folder]",
		Short: "Bold Commander - terminal file manager",
		Long: "Bold Commander (bc) is a keyboard-first, dual-pane terminal file manager.\n" +
			"Optional folder arguments open in the left and right panes.",
		Version: versionString(),
		Args:    cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := resolveStartPaths(args)
			if err != nil {
				return err
			}
			cfg.StartPaths = paths
			log.Info("starting bc", "version", versionString(), "config", cfg.Source)
			for _, w := range cfg.Warnings {
				log.Warn("config value ignored", "detail", w)
			}
			stop, err := startProfiling(cpuProfile, memProfile, traceFile)
			if err != nil {
				return err
			}
			defer stop()
			return runTea(cfg)
		},
	}
	cmd.Flags().StringVar(&cpuProfile, "cpuprofile", "", "write a CPU profile to this file (go tool pprof)")
	cmd.Flags().StringVar(&memProfile, "memprofile", "", "write a heap profile to this file on exit")
	cmd.Flags().StringVar(&traceFile, "trace", "", "write an execution trace to this file (go tool trace)")
	cmd.Flags().StringVar(&cfg.CwdFile, "cwd-file", "", "write the active folder to this file on exit (see: bc shell-init)")
	cmd.Flags().StringVarP(&cfg.StartWorkspace, "workspace", "w", "", "open a saved workspace (Alt+W saves them)")
	cmd.AddCommand(newConfigCmd(cfg), newDoctorCmd(cfg), newSetupCmd(), newShellInitCmd())
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	return cmd
}

// resolveStartPaths validates folder arguments and makes them absolute.
func resolveStartPaths(args []string) ([]string, error) {
	out := make([]string, 0, len(args))
	for _, a := range args {
		abs, err := filepath.Abs(remote.ExpandHome(a))
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("%s: folder not found", a)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s is not a folder", a)
		}
		out = append(out, abs)
	}
	return out, nil
}

// versionString reports the module version and VCS revision embedded by the Go toolchain.
func versionString() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "devel"
	}
	v := bi.Main.Version
	if v == "" || v == "(devel)" {
		v = "devel"
	}
	var rev, modified string
	for _, st := range bi.Settings {
		switch st.Key {
		case "vcs.revision":
			rev = st.Value
		case "vcs.modified":
			if st.Value == "true" {
				modified = "+dirty"
			}
		}
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if rev != "" {
		v += " (" + rev + modified + ")"
	}
	return v + " " + bi.GoVersion
}

// openLogFile opens <config dir>/bc.log for appending, starting fresh once it exceeds 5 MB.
func openLogFile() (*os.File, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	p := filepath.Join(dir, "bc.log")
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if info, err := os.Stat(p); err == nil && info.Size() > 5<<20 {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	return os.OpenFile(p, flags, 0o644)
}

func logLevel(level string) log.Level {
	switch level {
	case "debug":
		return log.DebugLevel
	case "warn":
		return log.WarnLevel
	case "error":
		return log.ErrorLevel
	default:
		return log.InfoLevel
	}
}

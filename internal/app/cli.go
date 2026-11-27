package app

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/arash/bc/internal/config"
	"github.com/arash/bc/internal/monitor"
	"github.com/arash/bc/internal/termpane"
	"github.com/spf13/cobra"
)

// exampleConfig documents every section; `bc config init` writes it when no config exists.
const exampleConfig = `# Bold Commander configuration. Everything is optional.
show_hidden: false
sort_by: name            # name | size | time | type
layout: dual             # dual | single | stacked
reduced_motion: false    # no shadows/animation

theme:
  preset: minimal-dark   # minimal-dark | minimal-light | high-contrast | terminal
  # overrides:
  #   accent: "#7aa2f7"

# How Enter opens files, by extension or exact name. {path} is replaced (or appended).
openers:
  # ".md":
  #   terminal: ["nvim", "{path}"]
  # ".mp4":
  #   terminal: ["ffplay", "-autoexit"]
  #   fallback_os: true

# User commands; run from Ctrl+R or their key. Placeholders: {path} {paths} {dir} {other} {name}
commands:
  # - name: Git status
  #   key: shift+f1
  #   run: ["git", "-C", "{dir}", "status"]
  #   terminal: true

# Rebind actions (ids are listed in Preferences > Keyboard Mapping).
keybindings:
  # copy: f8

connections:
  # - name: pi
  #   type: ssh
  #   host: 192.168.1.10
  #   user: me
  #   key_path: ~/.ssh/id_ed25519
  #   backend: native      # native (SSH+SFTP) | cli (ssh/scp binaries)

monitors:
  gpu: true

ai:
  # provider: anthropic    # API key from ANTHROPIC_API_KEY or "ant auth login"
  # model: claude-opus-5-5

# Explicit tool paths when they are not on PATH.
tools:
  # ffprobe: /opt/ffmpeg/bin/ffprobe
`

func newConfigCmd(cfg config.Config) *cobra.Command {
	c := &cobra.Command{Use: "config", Short: "Show or create the configuration file"}
	c.AddCommand(&cobra.Command{
		Use:   "path",
		Short: "Print the configuration directory and the loaded file",
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, err := config.Dir()
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "dir:   ", dir)
			fmt.Fprintln(cmd.OutOrStdout(), "loaded:", cfg.Source)
			return nil
		},
	})
	c.AddCommand(&cobra.Command{
		Use:   "init",
		Short: "Write an annotated example config.yaml (never overwrites)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, err := config.Dir()
			if err != nil {
				return err
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			path := filepath.Join(dir, "config.yaml")
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			if err != nil {
				if os.IsExist(err) {
					return fmt.Errorf("%s already exists", path)
				}
				return err
			}
			defer f.Close()
			if _, err := io.WriteString(f, exampleConfig); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "wrote", path)
			return nil
		},
	})
	return c
}

// newDoctorCmd reports which optional integrations are available.
func newDoctorCmd(cfg config.Config) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check optional tools and terminal capabilities",
		RunE: func(cmd *cobra.Command, _ []string) error {
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "bc %s on %s/%s\n\n", versionString(), runtime.GOOS, runtime.GOARCH)
			fmt.Fprintln(w, "Config:")
			fmt.Fprintf(w, "  source   %s\n", cfg.Source)
			for _, warn := range cfg.Warnings {
				fmt.Fprintf(w, "  ignored  %s\n", warn)
			}
			fmt.Fprintln(w)
			check := func(name, purpose string) {
				bin := cfg.Tools[name]
				if bin == "" {
					bin = name
				}
				if p, err := exec.LookPath(bin); err == nil {
					fmt.Fprintf(w, "  ok       %-12s %s (%s)\n", name, purpose, p)
				} else {
					fmt.Fprintf(w, "  missing  %-12s %s\n", name, purpose)
				}
			}
			fmt.Fprintln(w, "Tools:")
			check("ssh", "CLI backend for ProxyJump/ProxyCommand hosts")
			check("scp", "CLI backend transfers")
			check("ffprobe", "media metadata in previews")
			check("ffmpeg", "video thumbnails")
			check("chafa", "image previews in the terminal")
			check("pdftotext", "PDF previews")
			check("kubectl", "Kubernetes explorer")
			check("k9s", "Kubernetes (opened instead of the explorer when installed)")
			if p, ok := monitor.GPUTool(cfg.Tools["nvidia-smi"]); ok {
				fmt.Fprintf(w, "  ok       %-12s GPU monitor (%s)\n", "nvidia-smi", p)
			} else {
				fmt.Fprintf(w, "  missing  %-12s GPU monitor\n", "nvidia-smi")
			}
			fmt.Fprintln(w, "\nTerminal:")
			fmt.Fprintf(w, "  shell    %v\n", termpane.DefaultShell())
			fmt.Fprintf(w, "  TERM=%q COLORTERM=%q\n", os.Getenv("TERM"), os.Getenv("COLORTERM"))
			fmt.Fprintln(w, "\nAI chat:")
			switch {
			case cfg.AI.Provider == "":
				fmt.Fprintln(w, "  not configured (set ai.provider: anthropic)")
			case os.Getenv("ANTHROPIC_API_KEY") == "" && os.Getenv("ANTHROPIC_AUTH_TOKEN") == "":
				fmt.Fprintln(w, "  provider set; no ANTHROPIC_API_KEY in the environment (an \"ant auth login\" profile also works)")
			default:
				fmt.Fprintln(w, "  ready:", cfg.AI.Provider)
			}
			return nil
		},
	}
}

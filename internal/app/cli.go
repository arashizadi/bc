package app

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/integration"
	"github.com/arashizadi/bc/internal/monitor"
	"github.com/arashizadi/bc/internal/plugin"
	"github.com/arashizadi/bc/internal/termpane"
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

# Programs that show text without editing it. Default: md-reader, when it is installed.
#   preview:  prints the file for the preview window and the info pane. It gets the text on
#             standard input, or the file with {path}. {width} and {style} (dark | light) say
#             how to render it. ["builtin"] is bc's own rendering.
#   terminal: opens the file read-only in the terminal (Enter in the preview).
#             ["editor"] is $VISUAL or $EDITOR in its read-only mode.
#   command:  the same for a program with its own window.
readers:
  # ".md":
  #   preview: ["glow", "--width", "{width}", "--style", "{style}", "-"]
  #   terminal: ["glow", "--pager", "{path}"]
  # "*":
  #   preview: ["bat", "--color=always", "--style=plain", "{path}"]
  #   terminal: ["bat", "--paging=always", "{path}"]

# User commands; run from Ctrl+R or their key. Placeholders: {path} {paths} {dir} {other} {name}
commands:
  # - name: Git status
  #   key: shift+f1
  #   run: ["git", "-C", "{dir}", "status"]
  #   terminal: true
  # - name: Build
  #   key: shift+f2
  #   run: ["go", "build", "./..."]
  #   timeout: 10m          # background commands: Ctrl+R shows live output, Ctrl+X stops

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
  # Containers, pods and cloud storage open like hosts (My Computer also lists running
  # containers and rclone remotes when docker, podman or rclone is installed):
  # - name: web container
  #   type: docker         # or podman; needs sh, cat and tar inside the container
  #   host: web-1          # container name
  # - name: api pod
  #   type: kubepod        # kubectl exec; Enter on a pod in the Kubernetes explorer works too
  #   host: api-7d9f-abcde # pod
  #   namespace: prod
  #   container: app       # optional
  #   context: prod-eks    # optional kube context
  # - name: backups
  #   type: rclone         # any rclone remote: S3, GCS, Azure Blob, Drive, ...
  #   host: s3prod         # remote name from "rclone listremotes"

monitors:
  gpu: true

ai:
  # provider: anthropic    # API key from ANTHROPIC_API_KEY or "ant auth login"
  # model: claude-opus-5-5
  # share_folder: false    # don't send the active folder's path (Ctrl+F in the chat toggles it)

# How a long job that finishes in the background is announced: auto | terminal | system | off
# notify: auto

# Re-read every copied file and compare it with its source (slower, catches bad media).
# verify_copies: false

# Plugins live in folders with a plugin.yaml under <this folder>/plugins (docs/PLUGINS.md).
# plugins:
#   disabled: [some-plugin]

# Key preset: default | mc (Midnight Commander) | tc (Total Commander) | vim (ranger/lf
# style: j/k/h/l, gg/G, yy copy, dd move, dD delete). "keybindings:" entries win over it.
# keymap: default

# How many operations run at once (1-8). Operations on overlapping paths always wait
# for each other. Alt+O shows them all.
# parallel_jobs: 2

# Git status marks in panes and the branch in the header for folders in a work tree.
# git: true
# Content search: auto (ripgrep when installed: faster, follows .gitignore) | rg | builtin
# search_backend: auto

# Tell the terminal bc's folder (OSC 7) so new tabs and splits open there.
# report_cwd: true

# Explicit tool paths when they are not on PATH.
tools:
  # ffprobe: /opt/ffmpeg/bin/ffprobe

# Extra folders that need their name typed before deleting (system folders, home and
# ~/.ssh always do). They are never moved or renamed by bc.
protected_paths:
  # - ~/work/releases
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

// newSetupCmd changes other programs' settings so bc's keys reach it (with backups).
func newSetupCmd() *cobra.Command {
	c := &cobra.Command{Use: "setup", Short: "Adjust terminal settings for bc"}
	c.AddCommand(&cobra.Command{
		Use:   "windows-terminal",
		Short: "Unbind F11 (fullscreen) in Windows Terminal so it reaches bc's Pane Manager",
		Long: "Windows Terminal uses F11 for fullscreen (Alt+Enter does the same). This adds\n" +
			"{\"id\": null, \"keys\": \"f11\"} to the \"keybindings\" of every installed Windows Terminal\n" +
			"(stable and Preview), keeping a backup of each settings file next to it.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			w := cmd.OutOrStdout()
			files := wtSettingsFiles()
			if len(files) == 0 {
				fmt.Fprintln(w, "No Windows Terminal settings found.")
				return nil
			}
			for _, f := range files {
				changed, backup, err := unbindWTKey(f, "f11")
				switch {
				case err != nil:
					fmt.Fprintf(w, "failed   %s: %v\n", f, err)
				case changed:
					fmt.Fprintf(w, "unbound  F11 in %s\n         backup: %s\n", f, backup)
				default:
					fmt.Fprintf(w, "ok       F11 already reaches bc (%s)\n", f)
				}
			}
			fmt.Fprintln(w, "Fullscreen stays on Alt+Enter.")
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
			check(integration.DefaultReader, "Markdown previews and read-only mode (see readers: in config.yaml)")
			check("ssh", "CLI backend for ProxyJump/ProxyCommand hosts")
			check("scp", "CLI backend transfers")
			check("ffprobe", "media metadata in previews")
			check("ffmpeg", "video thumbnails")
			check("chafa", "image previews in the terminal")
			check("pdftotext", "PDF previews")
			check("kubectl", "Kubernetes explorer and files inside pods")
			check("docker", "files inside Docker containers")
			check("podman", "files inside Podman containers")
			check("rclone", "cloud storage (S3, GCS, Azure, Drive, ...)")
			check("k9s", "Kubernetes (opened instead of the explorer when installed)")
			for _, name := range configuredReaders(cfg.Readers) {
				check(name, "reader from config.yaml")
			}
			if p, ok := monitor.GPUTool(cfg.Tools["nvidia-smi"]); ok {
				fmt.Fprintf(w, "  ok       %-12s GPU monitor (%s)\n", "nvidia-smi", p)
			} else {
				fmt.Fprintf(w, "  missing  %-12s GPU monitor\n", "nvidia-smi")
			}
			fmt.Fprintln(w, "\nTerminal:")
			fmt.Fprintf(w, "  shell    %v\n", termpane.DefaultShell())
			fmt.Fprintf(w, "  TERM=%q COLORTERM=%q\n", os.Getenv("TERM"), os.Getenv("COLORTERM"))
			for _, f := range wtSettingsFiles() {
				data, err := os.ReadFile(f)
				if err != nil {
					continue
				}
				switch ok, err := wtKeyUnbound(data, "f11"); {
				case err != nil:
					fmt.Fprintf(w, "  ?        Windows Terminal settings unreadable (%v): %s\n", err, f)
				case ok:
					fmt.Fprintf(w, "  ok       F11 reaches bc in Windows Terminal (%s)\n", f)
				default:
					fmt.Fprintf(w, "  conflict F11 toggles Windows Terminal fullscreen, so the Pane Manager key never reaches bc\n")
					fmt.Fprintf(w, "           (%s)\n           fix: bc setup windows-terminal   (Ctrl+G also opens the Pane Manager)\n", f)
				}
			}
			fmt.Fprintln(w, "\nPlugins:")
			plugins, perrs := plugin.LoadAll(pluginsDir(), cfg.Plugins.Disabled)
			if len(plugins) == 0 && len(perrs) == 0 {
				fmt.Fprintf(w, "  none (%s)\n", pluginsDir())
			}
			for _, p := range plugins {
				fmt.Fprintf(w, "  ok       %-12s %d command(s), %d previewer(s), %d hook(s)  %s\n", p.Name, len(p.Commands), len(p.Previewers), len(p.Hooks), p.Dir)
			}
			for _, err := range perrs {
				fmt.Fprintf(w, "  error    %v\n", err)
			}
			fmt.Fprintln(w, "\nAI chat:")
			switch {
			case cfg.AI.Provider == "":
				fmt.Fprintln(w, "  not configured (set ai.provider: anthropic)")
			case cfg.AI.APIKeyEnv != "" && os.Getenv(cfg.AI.APIKeyEnv) == "":
				fmt.Fprintf(w, "  provider set, but %s (ai.api_key_env) is empty\n", cfg.AI.APIKeyEnv)
			case cfg.AI.APIKeyEnv == "" && os.Getenv("ANTHROPIC_API_KEY") == "" && os.Getenv("ANTHROPIC_AUTH_TOKEN") == "":
				fmt.Fprintln(w, "  provider set; no ANTHROPIC_API_KEY in the environment (an \"ant auth login\" profile also works)")
			default:
				fmt.Fprintln(w, "  ready:", cfg.AI.Provider)
			}
			return nil
		},
	}
}

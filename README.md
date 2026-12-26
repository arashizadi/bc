<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/icons/bc-white.svg">
  <img src="assets/icons/bc.svg" alt="Bold Commander icon" width="112" height="112">
</picture>

# Bold Commander (bc)

A keyboard-first, multi-pane terminal file manager in the tradition of Norton and Midnight
Commander, written in Go with [Bubble Tea](https://github.com/charmbracelet/bubbletea).
It runs on Windows, Linux and macOS, and browses local drives, SSH/SFTP hosts and
Kubernetes clusters with the same keys.

## Highlights

- **Panes your way**: two classic panes, a scrolling accordion, Windows-style snap/grid
  layouts with saved templates, and an info pane that previews whatever the cursor is on.
  Named workspaces (Alt+W, `bc --workspace NAME`) bring back tabs, panes and layout at once.
  With the mouse, drag items between panes (a menu asks Copy or Move).
- **Rich previews**: syntax highlighting for code (in the preview window and the info pane),
  rendered Markdown (Tab shows the source), and pictures drawn in true color without any
  external tool (chafa is used when installed; ffmpeg adds video thumbnails).
- **Safe file operations**: copies and moves run in the background (two at once by
  default; Alt+O shows each one's speed and time left, with pause and cancel per job);
  existing folders are merged (never replaced); overwrites are staged and swapped in only
  when complete; a crash leaves nothing hidden behind. Deletes go to the
  Recycle Bin/Trash, and bc says up front when something cannot be recovered. System
  folders and your home folder need their name typed before they can be deleted.
- **Fast**: frames render in well under a millisecond, slow drives and hosts never freeze
  the UI, and Windows copies use the system copy engine (keeping the Mark-of-the-Web and
  other metadata).
- **Remote**: SSH/SFTP with known-hosts verification, agent/key/password auth, pipelined
  transfers, and server-side copy/move between folders on the same host.
- **Kubernetes**: opens k9s when installed (and returns to where you were), otherwise a
  lean built-in explorer for namespaces, deployments and pods; Enter on a pod opens the
  files inside it.
- **Containers and cloud storage**: files inside Docker and Podman containers, and any
  rclone remote (S3, GCS, Azure Blob, Drive, ...), browse, preview and copy like a host.
- **Search & replace** across files, with regex, match case, a preview of every change,
  and backups for undo.
- **Keys you already know**: `keymap: mc`, `tc` or `vim` switches to Midnight Commander,
  Total Commander or vim-style (ranger/lf) keys; your own `keybindings:` still win.
- **AI chat with reviewable plans** (Ctrl+K, optional): Claude sees only what you send —
  your messages and files you attach (Alt+A). Asked to change files, it proposes a plan that
  bc checks and shows as a dry run; nothing runs until you apply it.
- **Plugins**: a folder with a `plugin.yaml` adds commands, previewers for any file type
  (e.g. `jq -C` for JSON) and hooks that run after operations; see
  [docs/PLUGINS.md](docs/PLUGINS.md).
- **Your config stays yours**: `config.yaml` is never rewritten; bc edits only the setting
  it saves, keeping your comments.

## Install

Build from source with Go 1.27 or newer:

```sh
go install github.com/arashizadi/bc/cmd/bc@latest
```

or clone and run `make build` (the binary lands in `./bin`). `make build-lean` (or
`go build -tags noai,norich`) leaves AI chat and syntax highlighting / rendered Markdown
out, for a binary less than half the size (either tag also works alone). Release
archives for Linux, macOS and Windows (amd64/arm64) come in both variants (`bc` and
`bc-lean`); see `.goreleaser.yaml`.

Releases ship an SPDX SBOM per archive and a keyless Sigstore signature of
`checksums.txt` (which covers every archive):

```sh
cosign verify-blob --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp 'https://github.com/arashizadi/bc/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt
```

Windows binaries are not Authenticode-signed (that needs a code-signing certificate), so
SmartScreen may warn on first run. The Microsoft Store signs what it distributes for free;
[packaging/msix](packaging/msix/README.md) builds the package for it.

Run `bc doctor` to see which optional tools were found (ssh, ffmpeg, chafa, pdftotext,
kubectl, k9s, nvidia-smi) and whether your terminal passes bc's keys through.

### Windows Terminal

Windows Terminal uses **F11** for fullscreen, so bc's Pane Manager key never arrives.
Run `bc setup windows-terminal` once to unbind it (a backup of your settings is kept, and
Alt+Enter still toggles fullscreen), or use **Ctrl+G**.

### Change to bc's folder when it exits

`bc shell-init <shell>` prints a small function (called `bcd`, since `bc` is also the Unix
calculator) that starts bc and, when you quit, changes the shell to the folder bc was in:

```powershell
bc shell-init pwsh | Out-String | Invoke-Expression   # add to $PROFILE
```

```sh
eval "$(bc shell-init bash)"   # ~/.bashrc or ~/.zshrc; fish: bc shell-init fish | source
```

While it runs, bc also tells the terminal its folder (OSC 7, and OSC 9;9 in Windows
Terminal), so a new tab or split opens there (`report_cwd: false` turns this off).

## Using bc

`bc [left] [right]` opens the two folders (or the last session). The footer shows the
F-keys; holding Shift or Ctrl switches it to the next layer of commands.

| Key | Action |
|---|---|
| Tab / Shift+Tab | Next / previous pane |
| Enter, Backspace | Open, go up |
| Space, Shift+Space | Select (this pane / everywhere) |
| F2 / F3 | Rename / search & replace |
| F5 | Refresh |
| F7 / F8 then F9 | Queue a move / copy, then run the queue |
| Del | Delete (to the trash, or permanently) |
| F11 or Ctrl+G | Pane Manager (layouts, grids, info pane) |
| Ctrl+R | User commands and their output |
| Ctrl+Y | Operation history (retry failed or interrupted jobs) |
| Ctrl+O | Embedded terminal |
| Ctrl+K | AI chat (optional, shows exactly what it sends) |
| F1 | Help for everything else |

## Configuration

`bc config init` writes an annotated example to the config folder (`bc config path`
prints where). Everything is optional: themes, openers per file type, user commands
(`commands:` with `timeout`, `confirm`, `terminal`), key bindings, SSH connections,
`protected_paths`, and AI settings. Environment variables `BC_*` override settings for one
run and are never written back.

### Readers

Text is shown in a reader before anything edits it. If
`md-reader` is on the `PATH` (or named under `tools:`), it renders Markdown in the preview
window and the info pane, and opens text files read-only (Enter in the preview; Shift+Enter
edits). `readers:` picks other programs, by extension, file name, or `"*"`:

```yaml
readers:
  ".md":
    preview: ["glow", "--width", "{width}", "--style", "{style}", "-"] # text on stdin
  "*":
    terminal: ["less", "-R", "{path}"] # read-only mode; "command:" for a GUI program
```

`preview: ["builtin"]` is bc's own rendering, and `terminal: ["editor"]` is `$VISUAL` or
`$EDITOR` in its read-only mode. Without md-reader bc does both of these. `bc doctor` shows
what it found.

## Development

```sh
make test          # unit and integration tests
make vet
BC_E2E=1 go test ./internal/app -run E2E -v   # drives the real binary in a ConPTY/PTY
```

CI runs gofmt, vet, tests (with the race detector on Linux and macOS), staticcheck for
all three systems, cross-compiles every release target, and runs govulncheck.

Design notes live in [RFC.md](RFC.md); terminal compatibility in
[docs/TERMINALS.md](docs/TERMINALS.md); the November 2026 audit and what changed because
of it in [docs/AUDIT-2026-11.md](docs/AUDIT-2026-11.md) and [CHANGELOG.md](CHANGELOG.md).

## License

Copyright (C) 2026 Arash Izadi

Bold Commander is free software: you can redistribute it and/or modify it under the terms of
the GNU General Public License as published by the Free Software Foundation, either version 3
of the License, or (at your option) any later version. It comes WITHOUT ANY WARRANTY; see
[LICENSE](LICENSE) for details. This is the license Midnight Commander uses.

Releases include `THIRD_PARTY_NOTICES.txt` with the licenses of the libraries bc is built
from (`go run ./tools/notices` writes it).

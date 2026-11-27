# Changelog

All notable changes to bc. Dates are UTC.

## Unreleased

Fixes from the [2026-11 audit](docs/AUDIT-2026-11.md).

### Data safety

- Folder conflicts merge instead of replacing the destination folder; the conflict
  policy applies per file and files that exist only at the destination are kept (local
  and remote). A failed overwrite during a move puts the source back.
- Retries run only the items that did not finish, and a retry never overwrites (it asks).
- "Move to Trash" checks first whether each item can be recovered (network/removable
  drives, a disabled or too-small Recycle Bin) and asks before anything is deleted
  permanently; all items go to the Recycle Bin in one call.
- `config.yaml` is no longer rewritten on quit; saving connections or layouts edits only
  those keys and keeps comments.
- Cross-drive moves flush copies to disk before deleting the source.
- Jobs are journaled when they start; after a crash, hidden staging items are restored
  under visible names and the job appears as "interrupted" (retryable).
- System folders, the home folder, `~/.ssh` and folders in `protected_paths` need their
  name typed before they are deleted, and are never moved or renamed.
- Replace-all uses the search's own matcher (regex, match case), previews the exact
  changes, skips files edited since the preview, and keeps backups.
- Names are validated before create/rename with plain messages (reserved Windows names,
  invalid characters, trailing dots and spaces).

### Security

- File names, previews, remote output, errors and chat replies are sanitized: no escape
  sequence (OSC 8 links, OSC 52 clipboard writes, title changes) or bidi spoofing
  character reaches the terminal.
- Windows copies keep the Mark-of-the-Web (Zone.Identifier) and other alternate streams.
- The AI chat header shows what is sent with each message; `ai.share_folder` and Ctrl+F
  control whether the folder path is included.

### Responsiveness and speed

- Deletes, remote preview/rename/create/download, slow local folders and the info pane
  no longer block the UI; deletes show progress and can be paused or canceled.
- SFTP calls honor their timeouts, and a dead link is detected by the keepalive within
  about 30 s.
- Copies and moves within one SSH server run on the server (rename, or `cp -pR`); SFTP
  transfers pipeline requests and move up to four files at once.
- Local copies use CopyFile2 on Windows (512 MB: 671 ms -> 209 ms here), clonefile on
  macOS and copy_file_range on Linux, copy small files in parallel, and keep folder times.
- Natural, allocation-free name sorting (10,000 entries: ~40 ms -> ~12 ms).
- Windows input no longer polls every 10 ms (ultraviolet upgrade): idle CPU ~0.45 s per
  20 s -> 0.

### Experience

- F11 conflicts with Windows Terminal: `bc setup windows-terminal`, `bc doctor` check,
  and Ctrl+G as a second Pane Manager key.
- The conflict dialog compares size and date and offers "Overwrite if newer" and
  "Overwrite all older".
- Background user commands keep their output, can be watched live and stopped (Ctrl+R),
  report exit codes, and accept a `timeout`.
- Windows hidden/system files follow the "show hidden" setting; online-only cloud files
  are marked and never downloaded by the info pane or search; drives are listed without
  probing.

### Engineering

- Dependencies: Bubble Tea 2.2.0, Lip Gloss 2.1.1, ultraviolet 2026-11-25, x/ansi 0.12.0,
  x/vt 0.1.0 (the Anthropic SDK stays at 1.78.0: 1.84 adds 2.3 MB of OpenTelemetry).
- staticcheck is clean on Linux, macOS and Windows and runs in CI.

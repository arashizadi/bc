# Changelog

All notable changes to bc. Dates are UTC.

## 0.1.0 (2026-12-26)

Fixes and features from the [2026-11 audit](docs/AUDIT-2026-11.md).

### Fixed in the 2026-12 bug audit

- "Delete files only" on a remote folder deleted the whole folder; it is refused now.
- A refused move to the trash is no longer reported as done, and Esc on a delete dialog no
  longer leaves a pending operation behind.
- Extracting the same archive twice in a row could delete the first result.
- Archives: hard links, repeated names, `tar -c .` archives and zips with some encrypted
  items now work; links that are skipped are reported; pause works on extract and zip.
- Copying a folder into itself through a link, or with a link that leads back to it, could
  fill the drive on Windows. Such links are left out and reported; other junctions are
  copied.
- Moving read-only files to another drive works; overwriting a file that is in use reports
  where its old version is; pipes and devices no longer hang a copy.
- Security: file names from a server can no longer lead out of the folder you copy to
  (Windows).
- Remote moves onto or into the same folder are refused, and a move keeps its source when
  anything in it could not be copied (which is reported).
- Remote folders with links back to themselves no longer copy forever.
- Bulk rename: a failure half-way can no longer overwrite files while putting names back.
- Undo: works for swapped or case-only renames and for moves between drives, keeps going
  past an item it cannot restore, and never overwrites files edited after a search &
  replace.
- Saving a linked config file (dotfiles) keeps the link.
- Questions from background jobs and connections wait until you close the window you are in,
  instead of replacing it.
- A selection no longer carries over unseen to another folder; starting a queue twice no
  longer runs it twice; rename, copy and move act on what was shown when their prompt
  opened.
- Recovery after a crash also finds half-finished files inside merged folders.
- SSH: keys from files work while an agent is running; passphrases are only asked for keys
  the server accepts.
- SSH: a server with several host keys is no longer reported as changed.
- ssh config: tabs, `=`, several names per `Host` and defaults from patterns such as `Host
  *` are understood; removing a host keeps everything else and leaves `config.bc-backup`.
- Kubernetes contexts are read from `KUBECONFIG` too.
- Linux: moving an item to the trash never replaces one whose record is missing.
- Search and replace: `^` and `$` mean the line in both, line endings stay as they are, and
  Ctrl+A and Ctrl+E work while a field has the focus.
- Pasted text is never taken for key presses, and pasted passwords keep their spaces.
- In yes/no questions `y` answers yes.
- Typing `D:` as a folder opens the root of that drive.
- bc could freeze for good when files changed at the moment you opened another folder.
- Folders that change all the time, are replaced, or change very fast stay up to date.
- Pasting a lot into the terminal pane while its shell is busy no longer blocks bc.
- AI chat: the result of a plan that ends late reaches the model, and an empty reply no
  longer breaks the chat.
- Security: file names can no longer run commands through tools that are batch files
  (Windows).
- $EDITOR with arguments or a quoted path works; terminals open in folders with ; in their
  name.
- Git marks follow changes made outside bc, and bc never holds up your own git commands.
- Comparing folders reports a file and a folder of the same name as different.
- Commands that redraw one line or never end it no longer fill the memory.
- Deleting a folder that contains a protected one needs its name typed, too.
- Security: names from servers and archives can no longer send control codes through the
  info pane.
- Measured folder sizes disappear when their content changes instead of going stale.
- `bc shell-init pwsh` works with non-English folder names in Windows PowerShell.
- The monitor no longer looks up or dials containers, pods and rclone remotes as if they
  were hosts, and a GPU reading disappears when nvidia-smi ends.
- Search with ripgrep finds matches in files whose names are not valid UTF-8.
- `bc doctor` checks the variable named in `ai.api_key_env`.
- Two bc windows no longer overwrite each other's preferences, bookmarks and connections,
  and edits made to `config.yaml` while bc runs are kept.
- A damaged state file is kept as `.damaged` and reported instead of silently replaced.
- A connection or preference that could not be saved is no longer reported as saved; the
  reduced motion choice survives a restart.
- bc starts when the current folder no longer exists.
- A file created just as a folder was opened could stay invisible until the next change.
- Quitting could hang on Windows when many files were changing.
- macOS: trashing two items with the same name within a second could destroy the first.
- Previewing a file on a slow drive, a cloud-only file or a pipe no longer freezes bc.
- A damaged image or document can no longer crash bc from the preview or info pane.
- UTF-16 text files, common on Windows, are previewed as text.
- A Kubernetes pane could stay on "Loading" for ever when a login helper outlived kubectl;
  the same goes for ssh and scp with a shared connection.
- Details of long videos are shown with only ffmpeg installed.
- `/` and home folders on servers need the typed confirmation before they are deleted.
- Text fields follow the caret, so the end of a long name or path is visible while editing,
  and clicks hit the right character.
- The AI chat can be scrolled back (PgUp/PgDn, mouse wheel); an answer longer than the
  window could not be read.
- With many tabs the active one is always shown.
- The monitor's network cards fit narrow terminals.
- All dependencies are up to date; the embedded terminal uses `charm.land/cvt`, the
  successor of a deprecated module.
- AI attachments that were shortened always say so, folder listings count toward the 1 MB
  limit, and pipes or devices are refused.
- Kubernetes: deployments that select their pods by rules (`matchExpressions`) list the right
  pods.
- macOS: showing a folder with thousands of files no longer uses up the files bc may open.
  Folders the system refuses to watch are now checked every two seconds instead of never.
- macOS: the trash works on volumes that lack a rename that never overwrites.
- macOS: copied text keeps its accents when the terminal sets no locale.
- Windows: bc could freeze or crash when watched folders were deleted or switched while
  files were changing. The library that watched folders could close handles that belonged to
  something else; bc watches folders itself now.
- Windows: started from the Start menu, bc opens your home folder instead of System32.

### New features

- bc is free software under the GPL, version 3 or later, like Midnight Commander. Releases
  carry the licenses of the libraries in it (`THIRD_PARTY_NOTICES.txt`).
- Microsoft Store: `packaging/msix/build.ps1` builds the packages; the Store signs them.
- **Clipboard**: copy paths (Alt+C) and names (Alt+Shift+C) to the system clipboard;
  over SSH through the terminal (OSC 52).
- **Bookmarks and jumps**: Alt+B bookmarks a folder, Alt+J jumps to bookmarks and
  frequently used folders (frecency).
- **Shell integration**: `bc shell-init` wrappers change the shell's folder on exit;
  the folder is reported to the terminal (OSC 7) so new tabs open there.
- **Command palette** (Ctrl+E or Alt+X): fuzzy search over every action and user command.
- **Folder sizes** on demand (Alt+S), **SHA-256 checksums** (Alt+H, checked against
  `.sha256`/`SHA256SUMS`), and optional **verify after copy** (`verify_copies`).
- **Notifications** when a long job finishes in the background (terminal or desktop).
- **Open in VS Code** (Alt+V, Remote-SSH for SSH folders) and **a terminal here** (Alt+T).
- **Undo** (Ctrl+Z) for moves, renames, creates and trash; a **trash browser** with
  restore (Alt+R).
- **Archives as folders** (zip, jar, tar, tar.gz, tar.bz2), extract (Alt+E) and zip
  (Alt+Z), refusing entries that would escape the destination.
- **Bulk rename** with a live preview (Alt+N) or in `$EDITOR` (Alt+Shift+N).
- **Compare folders** (Alt+=) and **sync** missing and newer items (Alt+Shift+=).
- **Git awareness**: status marks in panes, the branch in the header; content search
  uses ripgrep when installed.
- **Rich previews**: syntax highlighting (chroma), rendered Markdown (glamour, Tab shows
  the source), and pictures drawn in true color without external tools; previews read
  only the first 256 KB of a file.
- **Job center** (Alt+O): two operations at once by default (`parallel_jobs`), with
  speed, time left, per-job pause and cancel; operations on overlapping paths keep their
  order, and a failure holds the queue.
- **Keymap presets**: `keymap: mc`, `tc` or `vim` (also in Preferences), with new view,
  edit and new-folder actions.
- **Readers**: md-reader renders Markdown in the preview window and the info pane, and opens
  text files read-only. `readers:` in config.yaml picks other programs per file type.
- **Plugins**: folders with a `plugin.yaml` add commands, previewers and hooks
  ([docs/PLUGINS.md](docs/PLUGINS.md)).
- **Containers, pods and cloud storage**: Docker and Podman containers, files inside
  Kubernetes pods (Enter on a pod) and any rclone remote (S3, GCS, Azure Blob, Drive,
  SMB, WebDAV, ...) browse, preview and copy like an SSH host.
- **AI chat context and plans**: Alt+A attaches files or folder listings explicitly;
  asked to change files, the AI proposes a plan that bc checks and shows as a dry run,
  and nothing runs until it is applied.
- **Named workspaces** (Alt+W, `bc --workspace NAME`): tabs, panes and layout saved and
  reopened by name.
- **Drag and drop** between panes with the mouse (a menu asks Copy or Move).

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
- Listings sort by precomputed keys instead of moving whole entries.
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

- **Panes** show size and time columns, a full-width cursor, a scrollbar, and a last line
  with totals, free space, or the size of the selection. Click a column title to sort,
  again to reverse (Alt+Shift+S); the list no longer moves under a double-click.
- **Windows and dialogs** fit any terminal from 60x16 up; before, the help window could be
  taller than the screen. They have real shadows, and menus show each setting's value in a
  column of its own.
- **Search** lists matches in rows with the match highlighted below, and can be used with
  the mouse. **Help** scrolls, highlights what you search for, and starts at the first match.
- **Remapping a key** takes the key you press; its name can still be typed.
- What is behind an open dialog is always up to date.
- Text stays readable when the theme and the terminal background disagree.
- The info pane renders Markdown, and follows changes to the file it shows.
- Enter in the preview of a text file inside an archive opens a read-only copy; it used to
  hand the editor a path that does not exist.

### Engineering

- Dependencies: Bubble Tea 2.2.0, Lip Gloss 2.1.1, ultraviolet 2026-11-25, x/ansi 0.12.0,
  x/vt 0.1.0, Anthropic SDK 1.84.0 (it brings OpenTelemetry: +2.2 MB in the full build).
  New: chroma 2.27, glamour 2 (goldmark 1.8.7), x/image 0.48.
- staticcheck is clean on Linux, macOS and Windows and runs in CI.
- Build tags `noai` (no AI chat) and `norich` (no highlighting or rendered Markdown);
  the lean build uses both: about 14 MB instead of 39 MB on windows/amd64.
- Fuzz tests for the hand-written parsers; release archives carry SBOMs and a keyless
  signature; GitHub Actions are pinned by SHA.

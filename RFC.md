# Bold Commander (bc)

## RFC / Design Plan — Version 1

## Status

In Progress

## Author

OpenAI + User

## Target

Golang v1.26.1 for v1

## Future Direction

Rust for v2 if profiling proves core file operations, rendering, indexing, or remote I/O become bottlenecks.

---

# 1. Summary

Bold Commander (`bc`) is a modern multi-pane terminal file manager inspired by Norton Commander and Midnight Commander, but designed with stronger UX consistency, richer keyboard-first workflows, better remote connectivity, task visibility, and a modern TUI foundation.

Version 1 will prioritize:

* Stable keyboard-first navigation
* Multi-pane file management
* Bulk operations with persistent selections
* Prompt-driven command model
* Remote connection support (SSH/SCP first)
* Extensible tab and utility panel system
* Minimal, natural, eye-friendly visual design
* Strong internal architecture so v2 can evolve without rewrite

Version 1 will avoid trying to perfect every advanced feature immediately. It should establish a strong core, a clean architecture, and a trackable roadmap.

---

# 2. Goals

## Primary Goals

* Build a high-quality terminal commander that feels fast, predictable, and polished.
* Make every important action keyboard accessible.
* Support both local and remote browsing and file operations.
* Treat selections, queues, tabs, prompts, and operations as first-class objects.
* Provide a strong UX for copy/move/delete/search/rename/open.
* Keep implementation mostly in native Go plus carefully selected open-source libraries.

## Secondary Goals

* Support customizable theming and keymaps.
* Provide utility tabs such as terminal, monitors, and AI chat.
* Provide a future plugin and user-defined command system.
* Allow OS opener behavior with terminal-native overrides.

## Non-Goals for V1

* Full plugin marketplace
* Full k9s embedding as a native pane
* Distributed transfer orchestration
* Full IDE/editor replacement
* Full media preview engine
* Full GPU metrics portability on every OS

---

# 3. Design Principles

1. **Keyboard first** — mouse optional, never required.
2. **Predictable state** — every selection, queue, and operation should be visible.
3. **Safe by default** — destructive operations must be explicit.
4. **Minimal UI, rich workflows** — avoid visual noise, keep power accessible.
5. **Composable architecture** — commands, prompts, tabs, connections, and operations should be modular.
6. **Native-first implementation** — prefer Go stdlib; adopt libraries only where they clearly improve quality.
7. **Operational transparency** — background and blocking operations must always expose status.

---

# 4. Recommended Tech Stack

## Required libraries

* `cobra` / `cobra-cli` — CLI bootstrapping, subcommands, config/init utilities
* `viper` — configuration loading, overrides, profiles
* `bubbletea` — application runtime and event loop
* `bubbles` — table/list/textinput/viewport/help/spinner/progress components
* `lipgloss` — styling and theming
* `asciigraph` — lightweight monitor graphs

## Strongly recommended additions

* `github.com/charmbracelet/log` — structured logging
* `github.com/fsnotify/fsnotify` — file system refresh/watch support
* `github.com/ktr0731/go-fuzzyfinder` or internal fuzzy engine — quick finder prototype reference; final UI should stay Bubble Tea-native
* `github.com/sahilm/fuzzy` or `github.com/lithammer/fuzzysearch/fuzzy` — fuzzy matching
* `golang.org/x/crypto/ssh` — SSH support
* `github.com/pkg/sftp` — SCP/SFTP style file transfer support
* `github.com/shirou/gopsutil/v4` — system monitoring
* `github.com/atotto/clipboard` — optional clipboard integration
* `github.com/mattn/go-runewidth` — width correctness for TUI rendering
* `github.com/rivo/uniseg` — Unicode grapheme handling if needed
* `github.com/google/renameio` — safer atomic writes for config/session persistence
* `github.com/creack/pty` — terminal utility pane support
* `github.com/alecthomas/chroma/v2` — syntax highlighting for previews/help if needed

## Native Go libraries to favor

* `os`, `io`, `io/fs`, `path/filepath`, `archive/*`, `regexp`, `context`, `sync`, `time`, `net`, `os/exec`

---

# 5. High-Level Architecture

```text
cmd/
  bc/
    main.go
internal/
  app/
    model.go           # top-level Bubble Tea model
    update.go
    view.go
    keymap.go
    modes.go
  config/
    config.go
    defaults.go
    theme.go
    keybinds.go
  fs/
    entries.go
    walker.go
    watcher.go
    filters.go
    open.go
    delete.go
    copy.go
    move.go
    rename.go
  ops/
    manager.go
    queue.go
    worker.go
    task.go
    progress.go
  pane/
    pane.go
    browser.go
    preview.go
  tabs/
    manager.go
    navtab.go
    terminaltab.go
    aichattab.go
    monitorstab.go
  prompt/
    manager.go
    help.go
    rename.go
    search.go
    confirm.go
    create.go
    connections.go
    preferences.go
  remote/
    profile.go
    ssh.go
    sftp.go
    kube.go
  monitor/
    cpu.go
    mem.go
    disk.go
    net.go
    gpu.go
  selection/
    local.go
    global.go
    clipboard.go
  search/
    fuzzy.go
    find.go
    replace.go
  help/
    index.go
    manual.go
  session/
    state.go
    restore.go
  integration/
    opener.go
    terminal.go
    ffmpeg.go
    screenshots.go
pkg/
  types/
  ui/
```

## Core runtime domains

* **App state**: current mode, focus, prompts, layout, tabs, utility tabs
* **Pane state**: current path/remote path, cursor, filters, entries, preview state
* **Selection state**: local and global selections
* **Operation state**: queued/running/paused/completed/failed tasks
* **Connection state**: SSH/SFTP/Kube profiles and sessions
* **Config state**: theme, keymaps, openers, preferences
* **Session state**: restored tabs, paths, filters, recent actions

---

# 6. UX Model

## Main layout

Default layout:

* Left navigation pane
* Right navigation pane
* Footer command bar
* Top breadcrumb/title/status strip
* Optional preview/terminal/utility area depending on layout preset

## Modes

* Normal mode
* Prompt mode
* Selection mode
* Blocking operation mode
* Utility focus mode
* Help/manual mode
* Search/find mode

## Prompt philosophy

Each special key opens a focused prompt/modal/panel rather than scattering actions across random menus.

---

# 7. Keybinding Model

## Normal keys

* `F1` Help / Manual / About / Help Search
* `F2` Rename
* `F3` Search / Find / Replace
* `F4` Resource Monitors
* `F5` Refresh
* `F6` Connections
* `F7` Move queue
* `F8` Copy queue
* `F9` Paste / finalize queued move-copy
* `F10` Quit
* `F11` Tab Manager
* `F12` Preferences
* `Insert` Create file/folder
* `Delete` Delete options prompt
* `Home` Cursor first item
* `End` Cursor last item
* `PageUp` Scroll up
* `PageDown` Scroll down
* `Pause` Pause/resume focused operation
* `Space` Select item under cursor for bulk operations
* `Clear` Clear local selections
* `/` Local regex/text filter
* `.` Toggle hidden files
* `,` Local extension filter
* `Enter` Open selected item(s)
* `Backspace` Navigate parent / previous folder behavior configurable
* `Esc` Cancel / exit prompt
* `` ` `` Quick finder
* Typing alphanumerics starts jump-to-match buffer with 3 second timeout
* `Tab` Focus next navigation tab clockwise
* `Ctrl`/`Cmd` Focus next utility tab clockwise
* `PrintScreen` Item detail screenshot/export
* `ScreenLock` Blocking mode for current operation

## Shift-modified keys

* `Shift+F1..F12` User-defined commands/macros
* `Shift+/` Global pattern filter
* `Shift+,` Global extension filter (files only)
* `Shift+Space` Persistent cross-folder selection mode
* `Shift+Clear` Clear global selections
* `Shift+Tab` Focus previous navigation tab
* `Shift+Ctrl` / `Shift+Cmd` Focus previous utility tab
* `Shift+PrintScreen` Global print/export
* `Shift+Pause` Pause/resume all operations
* `Shift+Esc` Fast exit except when blocked by running ops or unsafe state
* `Shift+Right` Scroll right to see other pane
* `Shift+Left` Scroll left to see other pane

## Important implementation note

Some keys are not portable across all terminals. V1 must introduce a **Key Capability Layer**:

* Detect supported terminal sequences
* Map unsupported keys to alternates
* Show active terminal key support in Preferences > Keyboard

---

# 8. Functional Requirements

## 8.1 File browsing

* Multi-pane local browsing
* Sorting by name, size, time, type
* Hidden file toggle
* Symlink awareness
* Breadcrumb/path bar
* Refresh and watcher-driven updates
* Fast directory reads with lazy metadata where needed

## 8.2 Selection system

* Local selections per pane/tab
* Optional global persistent selections
* Cross-folder bulk selection support
* Clear visual distinction:

  * cursor item
  * locally selected items
  * globally selected items
  * queued operation items

## 8.3 Queue-based copy/move/paste

* `F7/F8` stage items into an operation queue
* `F9` review and execute queue
* Queue entries include source, target, type, conflict policy, remote/local endpoints
* Supports batching and pause/resume

## 8.4 Rename

* Single rename in V1 core
* Batch rename template in stretch goal
* Safe preview before applying

## 8.5 Search / Find / Replace

* Local current dir search
* Recursive search option
* Regex or plain text
* File-name search and content search separated clearly
* Replace available only after explicit file preview/confirmation

## 8.6 Resource monitors

* CPU
* RAM
* Disk
* Network
* GPU where available
* Local machine first
* Remote metrics later through SSH commands where possible
* Use simple charts and rolling history panels

## 8.7 Connections

* SSH profiles
* SCP/SFTP operations
* Saved connection profiles
* Connection browser tab
* Credential strategy:

  * SSH agent preferred
  * key path support
  * password prompt fallback
* Kube integration in post V1 only as launcher/bridge if present, not deep embed unless proven feasible

## 8.8 Tabs and utility areas

* Multiple navigation tabs
* Utility tabs: terminal, AI chat stub, monitors, connections
* Layout presets in Tab Manager
* Create/close/split tabs

## 8.9 Open behavior

* Default OS opener fallback
* Terminal-native opener override by extension
* User-configurable opener rules
* Smart handling:

  * directory => navigate
  * text => built-in preview or configured editor
  * binary/media => external or terminal-native tool if configured
  * example: `ffmpeg`/`ffplay` or custom scripts when available

## 8.10 Delete behavior

* File delete
* Recursive folder delete
* Delete only direct child files, preserve nested directories option
* Dry-run summary prompt required for destructive bulk actions

## 8.11 Screenshot/export

* Export item metadata/details
* Global export includes preview/details for selected items
* Since terminal screenshot portability is messy, V1 should treat this as **structured export** first:

  * markdown/text/json/html snapshot
  * optional image export later

## 8.12 Blocking mode / operation visibility

* ScreenLock-like mode blocks normal interaction and shows operation status prominently
* Useful for users who do not want “silent background” behavior

---

# 9. Non-Functional Requirements

## Performance

* Directory listing should feel instant for common folders
* Large folders should degrade gracefully with progressive rendering
* File operations must be cancellable when safe

## Reliability

* Operation journal for resumable or inspectable outcomes
* Strong error surfaces
* Safe conflict handling

## Portability

* Linux and macOS first
* Windows later if terminal capability layer is acceptable

## Accessibility

* Theme contrast modes
* Reduced motion option
* Clear focus indicators

---

# 10. Configuration Model

## Config file

Suggested path:

* `$XDG_CONFIG_HOME/bc/config.yaml` (falls back to `~/.config/bc/config.yaml`)
* Legacy `~/.config/bm/` files are read and migrated once; `BC_*` environment variables override config (legacy `BM_*` still honored)
* Session (`session.json`), user preferences (`userdata.json`), exports (`exports/`), and the log (`bc.log`) live in the same directory

## Areas

* theme
* keybindings
* openers
* connections
* monitors
* behavior
* layout presets
* terminal integration
* AI provider placeholders

## Example

```yaml
theme:
  inherit_terminal_colors: true
  preset: minimal-dark
behavior:
  show_hidden: false
  confirm_bulk_delete: true
  persistent_global_selection: true
openers:
  ".go":
    terminal: ["nvim"]
  ".mp4":
    terminal: ["ffplay", "-autoexit"]
    fallback_os: true
connections:
  profiles:
    - name: prod-box
      type: ssh
      host: example.internal
      user: ubuntu
keybindings:
  quit: "f10"
```

---

# 11. Theme System

## Visual direction

* Minimalistic
* Natural contrast
* Low eye strain
* Modern but calm
* Terminal color inheritance optional

## Required theme tokens

* background
* panel background
* primary text
* muted text
* accent
* warning
* error
* selection local
* selection global
* cursor
* border focused
* border unfocused
* progress
* success

## Font note

Because this is terminal-based, font is controlled by terminal/emulator. Preferences can guide users with font recommendations, not enforce fonts.

---

# 12. Icons

## Strategy

* Use Nerd Font-compatible icon sets when available
* Graceful fallback to text markers when not available
* Extension-to-icon mapping should be configurable and overridable
* Must support common programming and archive/media/document extensions

---

# 13. Internal State Design

## AppModel

```go
type AppModel struct {
    Config         config.Config
    Keymap         app.Keymap
    Tabs           tabs.Manager
    Utilities      tabs.UtilityManager
    Prompts        prompt.Manager
    Ops            ops.Manager
    Session        session.State
    Theme          config.Theme
    Status         app.StatusBar
    FocusMode      app.FocusMode
    Blocking       bool
}
```

## NavTab

```go
type NavTab struct {
    ID             string
    Panes          []pane.Browser
    ActivePane     pane.Side
    LocalSelection selection.Set
    GlobalRef      *selection.GlobalSet
    Filters        pane.FilterState
}
```

## OperationTask

```go
type OperationTask struct {
    ID             string
    Type           ops.TaskType
    Sources        []string
    Target         string
    RemoteSource   *remote.Endpoint
    RemoteTarget   *remote.Endpoint
    Status         ops.Status
    Progress       ops.Progress
    ConflictPolicy ops.ConflictPolicy
    CreatedAt      time.Time
}
```

---

# 14. Risks and Constraints

## Terminal key support

Not all terminals send distinct sequences for keys like `Pause`, `Clear`, `PrintScreen`, `ScreenLock`, or modified function keys.

**Mitigation**

* Capability detection
* Alternate keymap presets
* Preferences page showing unsupported keys

## Remote operations complexity

SSH/SCP/SFTP reliability, progress, and conflict handling can introduce major complexity.

**Mitigation**

* Limit V1 remote to profile management + remote browsing + copy/move basics
* Unify local/remote endpoints in one abstraction

## UI state explosion

Selections, tabs, prompts, operations, and remote sessions can create hard-to-reason-about state.

**Mitigation**

* Strict domain boundaries
* Message-driven updates
* Centralized reducers per subsystem

## Search and replace danger

Content replacement at scale can be destructive.

**Mitigation**

* Preview-first flow
* Explicit confirmation
* No blind replace in V1 without preview

---

# 15. Proposed Milestones

## Milestone 0 — Project Foundation

* Repo scaffold
* Cobra entrypoint
* Bubble Tea boot screen
* Viper config loading
* Logging and crash-safe startup

## Milestone 1 — Core Commander Shell

* Multi-pane layout
* Directory listing
* Cursor/navigation
* Hidden toggle
* Refresh
* Sorting
* Basic help footer

## Milestone 2 — Selection + File Operations

* Local selection
* Global persistent selection
* Copy/move queue
* Paste execution
* Delete prompt
* Create file/folder
* Rename

## Milestone 3 — Tabs + Prompts

* Multi-tab navigation
* Prompt manager
* Help/manual prompt
* Preferences prompt
* Tab manager prompt
* Quick finder

## Milestone 4 — Search + Open

* Local filter `/`
* Extension filter `,`
* Search/find UI
* Open with OS/terminal defaults
* Custom opener rules

## Milestone 5 — Operations Manager

* Task queue
* Progress tracking
* Pause/resume
* Blocking mode
* Conflict resolution prompts
* Operation history

## Milestone 6 — Connections

* SSH profile manager
* Remote browser tab
* SCP/SFTP transfer support
* Basic remote metrics

## Milestone 7 — Utilities

* Monitors tab
* Terminal tab
* AI chat placeholder tab
* Layout presets

## Milestone 8 — Polish

* Theme presets
* Localization multi-language support (only English for now and later other languages can be added)
* Icon support
* Session restore
* Export/screenshot v1
* Docs and examples
* Create table-driven test for each function

---

# 16. Trackable Delivery Plan

## Epic A — Bootstrap and platform

 • A1 Initialize repo with Cobra/Cobra-CLI

 • A2 Add Bubble Tea root app and rendering loop

 • A3 Add Viper config load/save

 • A4 Add structured logging

 • A5 Add app lifecycle and panic-safe shutdown

 • A6 Define internal package boundaries

## Epic B — Core navigation

 • B1 Implement pane model

 • B2 Read and render directory entries

 • B3 Cursor movement and page movement

 • B4 Home/End support

 • B5 Breadcrumb/path bar

 • B6 Refresh support

 • B7 Hidden files toggle

 • B8 Sorting options

 • B9 Directory watcher integration

## Epic C — Keymap and input engine

 • C1 Build key capability detector

 • C2 Implement default keymap

 • C3 Implement customizable key binding layer

 • C4 Implement type-to-jump with timeout

 • C5 Implement fallback aliases for unsupported keys

 • C6 Keyboard support diagnostics page

## Epic D — Selections

 • D1 Local selection model

 • D2 Global persistent selection model

 • D3 Selection rendering states

 • D4 Space/Shift+Space behavior

 • D5 Clear/Shift+Clear behavior

 • D6 Selection transfer across tabs/folders

## Epic E — File operations

 • E1 Create file/folder prompt

 • E2 Rename prompt

 • E3 Delete prompt and strategy variants

 • E4 Copy queue staging

 • E5 Move queue staging

 • E6 Paste review prompt

 • E7 Conflict policy support

 • E8 Safe operation executor

 • E9 Pause/resume single operation

 • E10 Pause/resume all operations

## Epic F — Tabs and layout

 • F1 Navigation tab manager

 • F2 Utility tab manager

 • F3 Clockwise/counter-clockwise focus switching

 • F4 Add/close tab flows

 • F5 Layout presets

 • F6 Session restore for tabs/layout

## Epic G — Prompt system

 • G1 Prompt manager framework

 • G2 Help/manual prompt

 • G3 Preferences prompt

 • G4 Connections prompt

 • G5 Search/find prompt

 • G6 Confirm/cancel prompt patterns

 • G7 User-defined function prompt bindings

## Epic H — Search/filter/open

 • H1 Local filter /

 • H2 Global filter Shift+/

 • H3 Local extension filter ,

 • H4 Global extension filter Shift+,

 • H5 Quick finder using fuzzy match

 • H6 Search file names recursively

 • H7 Search file contents recursively

 • H8 Replace workflow with preview

 • H9 Opener registry

 • H10 OS default opener integration

 • H11 Terminal-native opener detection

## Epic I — Operations UI

 • I1 Task queue model

 • I2 Progress bars and status panel

 • I3 Blocking mode UI

 • I4 Operation history log

 • I5 Retry/inspect failed tasks

 • I6 Notifications/toasts/statusline updates

## Epic J — Remote connectivity

 • J1 Connection profile schema

 • J2 SSH auth flows

 • J3 SFTP remote browsing

 • J4 SCP/SFTP transfer execution

 • J5 Remote/local unified endpoint model

 • J6 Remote metrics commands

 • J7 Kube launcher / integration feasibility spike

## Epic K — Utilities

 • K1 Local system monitor panel

 • K2 CPU/RAM/Disk/Network graphs

 • K3 GPU detection where available

 • K4 Terminal utility pane via PTY

 • K5 AI chat placeholder framework

 • K6 Screenshot/export v1

## Epic L — Visual system

 • L1 Theme token model

 • L2 Default minimal-dark theme

 • L3 Terminal color inheritance mode

 • L4 Icon registry and fallback behavior

 • L5 Accessibility and contrast presets

## Epic M — Quality

 • M1 Unit tests for FS and filters

 • M2 Integration tests for operation queues

 • M3 Snapshot tests for key views

 • M4 Profiling harness

 • M5 Cross-terminal compatibility matrix

 • M6 Linux/macOS packaging

# 17. Suggested V1 Scope Cut

To keep V1 realistic, the initial release should include:

* Multi pane local browsing
* Tabs
* Local/global selections
* Copy/move/delete/create/rename
* Filters and quick finder
* Open with configurable rules
* Operations queue with progress/pause
* SSH/SFTP remote browsing and transfer basics
* Preferences/help/theme support
* Local system monitors

These should be moved to post-v1 or experimental:

* Deep k9s embedding
* Full AI chat
* Image-based screenshots
* Advanced batch rename
* Full remote metrics parity
* Complex replace workflows across very large trees

---

# 18. Recommended Development Order

1. Foundation
2. Core navigation shell
3. Key/input engine
4. Selection model
5. Local file operations
6. Prompt system
7. Tabs/layout
8. Filters/search/open
9. Operations manager
10. Remote support
11. Utilities and polish

---

# 19. Acceptance Criteria for V1

V1 is successful if a user can:

* Browse multiple directories side by side
* Select items locally and globally
* Queue copy/move operations and execute them safely
* Create, rename, delete, and open files/folders
* Use keyboard-driven filters and quick finder
* Manage multiple tabs and utility panels
* Connect to a remote host and transfer files
* Monitor running operations and pause/resume them
* Use a clean, low-strain theme with configurable behavior

---

# 20. Open Questions

1. Should Backspace mean parent directory only, or history back with configurable option?
2. Should Enter on mixed file+folder selections always split into new tabs, or ask when the count is high?
3. Should global selection persist across app restart?
4. What is the exact boundary for “terminal-native opener” detection?
5. Should remote browsing use SFTP semantics only, or mix SCP execution for transfers?
6. How much kube integration belongs in V1 versus simply launching `k9s` inside a utility tab?
7. Which terminals must be first-class supported at launch?

---

# 21. Immediate Next Step

Start with **Milestone 0** and **Milestone 1** only, and produce:

* repo skeleton
* core Bubble Tea app shell
* pane renderer
* directory listing
* key input abstraction
* config bootstrap

After that, build the selection and operations model before remote features.

---

# 22. Implementation Progress (Current)

## Milestone Status

Re-baselined 2026-10-04 after the platform upgrade and RFC feature pass.

* Milestone 0 — Completed (CLI: folder args, `--version`, `config init|path`, `doctor`, profiling flags; file logging)
* Milestone 1 — Completed (fsnotify watcher with debounced refresh; segmented breadcrumb with click navigation)
* Milestone 2 — Completed (trash or permanent delete with dry-run summary)
* Milestone 3 — Completed (tab manager menu, layout presets dual/single/stacked, full session restore incl. tabs and global selection)
* Milestone 4 — Completed (name/content/regex search, opener registry with terminal/GUI/OS rules)
* Milestone 5 — Completed (background jobs, pause/cancel, conflict prompts, on-disk journal with retry)
* Milestone 6 — Completed (native SSH/SFTP: agent/key/passphrase/password/keyboard-interactive auth, known_hosts TOFU, async listing, transfers with progress, remote metrics; CLI fallback for proxied hosts)
* Milestone 7 — Completed (monitors incl. GPU, embedded PTY terminal, AI chat via the Claude API)
* Milestone 8 — Completed (theme tokens and four presets, reduced motion, export as Markdown/HTML/JSON/text, snapshot tests, CI and GoReleaser packaging)

## Delivered Highlights

* Two-pane keyboard-first shell with sorting, filters, hidden toggle, quick finder, and typed jump buffer.
* Selection model (local/global), queue staging and paste flow with conflict policies (`skip`, `overwrite`, `rename`).
* Modal-driven flows for rename/create/delete/move/copy/paste/quit and connections.
* My Computer root-back view showing local drives and configured SSH entries.
* Connections menu with browse/add flows for SSH, SFTP, and Kube profile types.
* Session persistence, structured export, keyboard capability diagnostics, and shadow rendering toggle in Preferences.
* Makefile + Devbox bootstrap and baseline test coverage for core fs/ops/search/session domains.
* Command/runtime name standardized to `bc` (entrypoint moved to `cmd/bc`; compatibility `bm` runtime alias removed).
* Shift queue semantics added:
  * `F7/F8` execute per-thread immediately
  * `Shift+F7/Shift+F8` queue for batch processing
  * `Shift+F9` processes shift queue
  * `F9` is blocked while shift queue has pending items.
* Per-pane metadata footer added (type/size/ext/mtime) with wrap-safe truncation.
* Back navigation now restores cursor to the previously visited child directory.
* Create file/folder supports recursive nested paths for both files and directories.
* Connections add flow narrowed to SSH/SFTP/Kube (SCP entry removed from add menu).
* Connections known list supports recency sort (last used), type-ahead jump, and delete confirmation.
* Connections known list supports in-place edit (`E`) with prefilled syntax and active-connection double-confirmation for safe edit/delete.
* SSH connection open path now performs preflight validation before pane navigation and reports actionable errors without navigating into invalid pseudo-paths.
* Preferences improved with nested submenus:
  * `File Already Exist Policy` (`Skip`, `Overwrite`, `Keep Both`, `Ask Me Anytime`)
  * `Caret` styles (`Block`, `Bar`, `Underline`, `None`) with preview.
* Prompt/modal usability improvements:
  * submenu back via `Backspace`
  * prompt input undo/redo via `Shift+Backspace` and `Ctrl+Shift+Backspace`
  * explicit status messages for Open/Apply/Cancel flows.
* Modal rendering hardening:
  * ANSI-safe overlay composition
  * no clipping when modal is larger than pane content
  * 3D shadow style and shadow toggle in Preferences.
* Monitoring/observability upgrades:
  * `F4` monitor modal now renders per-resource separated cards/sections (CPU, Memory, Network, Disk, Disk Usage, per-interface Network, Connection Resources).
  * Combined Rx/Tx and Read/Write graphs with color-linked labels and adaptive de-overlap to keep both lines visible.
  * Scaled throughput units with two-decimal formatting (`KB/s`, `MB/s`, `GB/s`, `TB/s`).
  * Per-interface network cards include IPv4/IPv6, MTU, packet counters, and throughput trends (two cards per row).
  * Connection resource section includes endpoint health, latency, resolved IPv4/IPv6, and Kubernetes API port reachability probe.
* Shift monitor bar (`Shift+F4`) improvements:
  * Bar includes system CPU usage percentage, system memory used/total, network Rx/Tx throughput, and Rx/Tx packet rates (gopsutil).
  * Toggle state persists across restarts via user data and auto-restores at startup.
* Mouse mode status:
  * Implemented baseline pane selection/click interactions and key-guide click triggers.
  * Pending polish: footer hit-testing consistency, double-click calibration edge cases, and richer modal text-field mouse selection semantics.
* Monitor performance improvements:
  * Sampling moved to async Bubble Tea commands/messages (`monitorSampleCmd` + `monitorSampleMsg`) to reduce UI stutter while scrolling and interacting.
  * View rendering now consumes cached sampled state instead of repeatedly collecting heavy metrics during render.
* Globalization/i18n updates:
  * Additional user-facing status strings in `model.go` migrated to template-backed keys in `internal/app/i18n/en.tmpl`.
  * Continued enforcement that UI-visible/static text is template rendered for future language expansion.

## Audit fixes (2026-10-04)

Data safety:
* `..`, drive roots, and connection launchers are excluded from every file operation (select, copy, move, rename, delete).
* Overwrite stages the new content next to the destination and swaps it in only after it is complete; overwriting a folder that contains the source is refused.
* (2026-11) `config.yaml` belongs to the user: bc never rewrites it on quit. Saving a connection or a layout template edits only that key's lines (comments elsewhere and inside the key are kept); environment overrides, defaults and derived paths are never written back, and a file bc cannot parse is left untouched with an error.
* (2026-11) Existing folders are **merged**: the conflict policy applies per file, and files that exist only at the destination are kept (previously "Overwrite" replaced the whole folder). A move swaps a staged file in before deleting its source, and a failed swap puts the source back.
* Copying a folder into itself is refused; Windows/macOS paths compare case-insensitively.
* Rename never replaces an existing item and rejects separators/`..`; delete confirmation lists the items.
* Case-insensitive replace uses offsets from the original text (lowercasing changed byte lengths and corrupted files); replace-all needs a second Ctrl+A.
* A failed queue keeps only unfinished tasks.

Security / platform:
* Windows opener uses ShellExecute (file names containing `&`, `|`, `^` could run commands through `cmd /c start`).
* Cross-drive moves on Windows fall back to copy+delete (ERROR_NOT_SAME_DEVICE was not detected).
* ssh/scp: `--` before the host, BatchMode and key file on every call, `~` expansion fixed (SSH browsing previously always failed), pane-path parsing fixed (connection keys contain `|`), scp local paths passed relative so drive letters are not read as hosts, conflict policy honored for remote transfers.
* Terminal editors run through `tea.ExecProcess`; GUI editors are started detached; editor arguments are kept.
* Symlinked folders and junctions are navigable.

Operations:
* Copy/move run in a background goroutine with progress, pause gate, cancellation (partial files removed), per-item conflict prompts, and blocking-mode overlay. Keys: Pause/Ctrl+P, Shift+Pause, Ctrl+X, ScreenLock/Ctrl+B.

Code health:
* `internal/app/model.go` split by concern (navigation, fileops, preview, prompts, prefs, connections, search, monitor, help, jobs, remote_ssh).
* Golden view snapshots (`make golden` to update), view height/width clipping fixes, template-key coverage test, atomic writes for config/session/userdata, user-visible status strings moved to templates.

## Platform (2026-10-04)

* Go 1.27; all dependencies at their latest releases, including Bubble Tea v2, Lip Gloss v2, and charm log v2.
* Declarative `tea.View` (alt screen, mouse, window title, native progress bar, keyboard enhancements); bare-Shift detection uses key release events instead of polling global key state.
* `encoding/json/v2` for state files (duplicate keys and invalid UTF-8 rejected), `os.Root` for traversal-safe create/rename, `go fix` modernizers applied.
* Render ~3x faster (single join instead of repeated `JoinVertical`), content search ~7x faster (bounded parallel reads, whole-file pre-match).

## RFC feature pass (2026-10-04)

| Item | Implementation |
|---|---|
| B5 | Breadcrumb segments in the path line; mouse click navigates |
| B9 | `internal/fs/watcher.go` (fsnotify, per-folder debounce) |
| C3 | `keybindings:` in config, RFC aliases, conflict resolution; Preferences remaps layered on top |
| E3/§8.10 | Move to Trash (Recycle Bin, ~/.Trash, freedesktop Trash) and dry-run counts/size |
| F5/F6/D2 | Layout presets; session stores tabs, active tab, layout, global selection |
| G7 | `commands:` with placeholders, key bindings, confirm, terminal/background modes; Ctrl+R palette |
| H6/H7 | Ctrl+N name search (globs), Ctrl+G regex with `$n` replace expansion |
| H9/H11 | `openers:` rules (terminal via ExecProcess, GUI detached, OS fallback) |
| I4/I5 | `journal.jsonl` (bounded) and Ctrl+Y history with retry |
| J2–J6 | `internal/remote` native client and pool; `sshtest` in-process server for tests |
| K3 | nvidia-smi sampling in the F4 monitor |
| K4 | `internal/termpane` (ConPTY / Unix PTY + VT emulator), Ctrl+O |
| K5 | `internal/aichat` (official Go SDK, streaming, refusal fallback), Ctrl+K |
| K6 | `internal/export` Markdown/HTML/JSON/text |
| L1–L5 | `internal/theme` tokens; minimal-dark/light, high-contrast, terminal presets; overrides; reduced motion |
| M4 | `--cpuprofile/--memprofile/--trace`; benchmarks (`make bench`) |
| M5 | `docs/TERMINALS.md` matrix and `bc doctor` |
| M6 | `.github/workflows` (CI matrix, govulncheck, release) and `.goreleaser.yaml` (archives, deb/rpm/apk) |
| §24 | Tool discovery: `tools:` config path → PATH → bundled `tools/` next to the binary |

## UI pass (2026-10-04)

| Area | Implementation |
|---|---|
| Multi-pane | 2-8 panes (`internal/app/windows.go`), pane manager on F11 (tab manager moved to Shift+F11); one optional info (peek) pane showing the cursor item of the last focused navigator |
| Grid layouts | Windows-style snap templates (Halves, Main + stack, Thirds, Quad, Center focus, ...), live grid editor in the Pane Manager, user templates saved to config.yaml `layouts:` |
| Layouts | Tiled, Accordion (horizontal strip, at least N per screen, more on wide/zoomed-out terminals, scroll gutters), Single, Stacked; persisted per session |
| F-key layers | Plain / Shift / Ctrl / Ctrl+Shift F1-F12 (`fkeys.go`); the footer follows held modifiers where the terminal reports them; footer buttons and header tabs are clickable |
| Visual language | Controls (buttons, key caps, tabs) on filled backgrounds; stats as plain text; new theme tokens button, key_cap, highlight |
| Dialogs | Shared layout (`dialogs.go`): title + rule, Yes/No-style button bars, highlighted scrolling menus, input fields, key-cap hints, exact mouse hit areas |
| J7 Kubernetes | k9s handoff via `tea.ExecProcess` (bc resumes where it was); built-in explorer (`kube.go`): namespaces → deployments → pods → `kubectl describe` |
| K4 | Embedded terminal now forwards modified special keys (xterm encoding) |

## Remaining

* J7 Kubernetes: the built-in explorer is read-only and lean by design (deployments only; no logs/exec/edit). Use k9s for the rest.
* M5: interactive verification on terminals other than Windows/ConPTY is still to be recorded.
* The CI and release workflows have not run yet (the repository has no remote).

---

# 23. Template Mechanics

UI text rendering is implemented through Go templates (`text/template`) in:

* `internal/app/templates.go` (loader/renderer)
* `internal/app/i18n/<lang>.tmpl` (language text files)

## Scope rendered by templates

* Header/status/footer text blocks
* Pane path/filter lines
* Entry row text payloads
* Prompt bodies (default/help/preferences)
* Sub-menu and confirm option lines
* Button/hint rows in prompt dialogs
* Utility/menu panel text

## Rendering model

* Templates produce the textual payload for UI components.
* Lipgloss is used for styling, borders, spacing, centering, and shadows.
* This separation keeps text generation deterministic and centralized while preserving flexible TUI styling.
* Language is selected by config (`language`, default `en`) and templates fallback to English if a key/language is missing.
* Additional migration completed for model status/summary strings (sort, queue, delete counts, quick finder/search summaries, replace summaries, utility summary, connection summary) into template keys.

## Current rule

* Any new UI/submenu/button text should be added to language template files (`internal/app/i18n/*.tmpl`) and rendered via the shared template renderer before style/layout composition.

---

# 24. Cross-Platform Media Tool Bundling Plan

To support media preview features consistently across Windows, macOS, and Linux with minimal user setup, `bc` should use a layered discovery and fallback model.

## Runtime strategy

1. Detect tools from explicit config paths first (`ffprobe`, `ffmpeg`, `chafa`).
2. If not configured, detect from `PATH`.
3. If not found, check bundled per-OS binaries (if shipped).
4. If still unavailable, fall back to builtin metadata/placeholder behavior without blocking UI.

## Preferred backend mode

* `ffprobe+ffmpeg+builtin-fallback` (recommended):
  * `ffprobe` for fast metadata
  * `ffmpeg` for richer media extraction workflows when enabled
  * `chafa` for terminal image rendering when enabled
  * builtin fallback when any external tool is missing

## Platform packaging notes

* Linux:
  * package manager / devbox installs (`ffmpeg`, `chafa`)
  * optional bundled binaries for portable builds
* macOS:
  * Homebrew installs (`ffmpeg`, `chafa`) as primary path
  * optional bundled app resources for distribution builds
* Windows:
  * support `winget`/`scoop`/`choco` installed binaries on `PATH`
  * provide optional bundled binaries in a versioned app folder for zero-setup installs
  * allow explicit binary path overrides in Preferences for environments without global PATH setup

## Distribution guidance

* Keep external tools optional, never hard-required for app startup.
* Surface backend status in Preview/Preferences (installed/missing/disabled).
* Maintain strict async timeouts for probes/renders to protect UI responsiveness.

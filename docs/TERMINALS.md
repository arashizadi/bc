# Terminal compatibility (RFC M5)

bc renders with Bubble Tea v2, which detects terminal capabilities at runtime. Features
degrade gracefully; nothing below is required to use bc.

## How to check your terminal

- `bc doctor` — lists optional tools (ssh/scp, ffprobe, chafa, pdftotext, nvidia-smi), the
  shell used by the embedded terminal (Ctrl+O), and color-related environment variables.
- Preferences (F12) → **Keyboard diagnostics** — shows which keys your terminal actually sent
  during this session. Use it to confirm F-keys, Shift+F-keys, Pause, PrintScreen, Insert.

## Feature matrix

| Feature | Needs | Fallback |
|---|---|---|
| Colors / themes | 256-color or truecolor | `theme.preset: terminal` uses the 16 themeable ANSI colors |
| Shift-key guide (hold Shift) | Key release events: Windows console, kitty keyboard protocol (kitty, WezTerm, foot, Ghostty, recent iTerm2) | Hint appears when a Shift+key combination is pressed |
| Native progress bar while copying | OSC 9;4 (Windows Terminal, ConEmu, Ghostty, WezTerm) | In-app progress line above the status bar |
| Mouse (click, double-click, wheel) | SGR mouse reporting (all modern terminals) | Keyboard only; enable in Preferences |
| Bracketed paste | Most modern terminals | Pasted text arrives as keystrokes (only into text fields) |
| Pause / ScreenLock / PrintScreen keys | Often not sent by terminals or captured by the OS | Ctrl+P, Ctrl+B, and the export menu via remapping (Preferences → Keyboard Mapping or `keybindings:`) |
| Shift+F1..F12 | Usually sent as F13..F24 or modified F-keys; both are recognized | Ctrl+R command palette |
| F11 (Pane Manager) | Windows Terminal binds F11 to fullscreen; `bc setup windows-terminal` unbinds it (backup kept; Alt+Enter still toggles fullscreen) and `bc doctor` reports it | Ctrl+G |
| Ctrl / Ctrl+Shift F-keys | xterm modified F-key sequences (most terminals; some reserve a few for themselves) | Remap with `keybindings:` |
| Footer switches layer (⇧/^ marks light up) while Shift/Ctrl is held | Bare modifier key events: Windows console, kitty keyboard protocol | Layer shows for 1.5 s after a modified F-key press |
| Embedded terminal (Ctrl+O) | ConPTY (Windows 10 1809+) or a Unix PTY | — |

## Verified

| Environment | Status |
|---|---|
| Windows 11, ConPTY + PowerShell 7 (automated tests: PTY shell, rendering, resize) | verified |
| Windows 11, bc itself inside ConPTY (`BC_E2E=1` end-to-end test: Shift/Ctrl/Ctrl+Shift F-keys, pane manager, dialogs) | verified |
| Headless Bubble Tea program loop (automated smoke tests) | verified |
| Linux / macOS builds (cross-compiled; CI runs the test suite on both) | builds verified; interactive use not yet recorded |
| Windows Terminal, iTerm2, kitty, WezTerm, GNOME Terminal, tmux | expected to work per the matrix above; please record results here |

To add a row, run bc in the terminal, open Keyboard diagnostics, press the keys from the
matrix, and note which ones arrive.

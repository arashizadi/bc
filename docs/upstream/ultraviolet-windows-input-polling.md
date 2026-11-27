# DRAFT — upstream report (not sent)

**Where to file:** https://github.com/charmbracelet/ultraviolet/issues (the Windows input
reader lives in ultraviolet; Bubble Tea v2 uses it). Optionally link it from a Bubble Tea
issue, since that is where users notice it.

**Attach:** `ultraviolet-windows-input-wait.patch` (same folder) if a PR is welcome.

---

## Title

Windows: input reader polls the console every 10 ms while idle

## Body

### What happens

On Windows, `TerminalReader.streamData` (terminal_reader_windows.go) waits for input
with a peek-and-sleep loop:

```go
for {
	records, err = peekNConsoleInputs(cc.conin, readBufSize)
	...
	if len(records) > 0 {
		break
	}
	// Sleep for a bit to avoid busy waiting.
	time.Sleep(10 * time.Millisecond)
}
```

So every Bubble Tea v2 program wakes up ~100 times per second while the user is not
typing. On a laptop this shows up as constant background CPU use, prevents the CPU from
staying in deep idle states, and costs battery. Programs that are otherwise completely
idle (no ticks, no animations) still use measurable CPU.

### Measurements

A minimal Bubble Tea v2 program (prints the keys it receives, no timers) running in a
ConPTY, CPU time from `Get-Process` over 20 s without input, then 35 keystrokes at
irregular intervals (latency = key written to the PTY until it appears on screen). Three
alternating runs of each build:

| | idle CPU | key latency p50 / p90 / max |
|---|---|---|
| v2.0.10 / ultraviolet 006e29f97886 | 0.67 s / 0.69 s / 2.23 s per 20 s idle (3 runs) | 32–153 ms / 64–777 ms / 0.17–3.3 s |
| with the patch below | 0.19 s / 0.14 s / 0.17 s per 20 s idle (3 runs) | 26–105 ms / 86–630 ms / 0.13–0.92 s |

Environment: Windows 11 Pro 10.0.26200, Go 1.27, `charm.land/bubbletea/v2` v2.0.10,
`github.com/charmbracelet/ultraviolet` v0.0.0-20260811164956-006e29f97886. CPU profiles
of an idle program show the time in `peekNConsoleInputs` → `PeekConsoleInput` called from
the sleep loop.

### Suggested fix

The console input handle is a waitable object: it is signaled whenever the input buffer
holds events. Instead of sleeping, `streamData` can block on it together with a cancel
event, which `conInputReader.Cancel` sets. ultraviolet already uses this pattern in
`poll_windows.go` (`WaitForMultipleObjects` on `CONIN$` + a cancel event).

```go
// conInputReader gets a manual-reset cancel event (created in NewCancelReader,
// set in Cancel, closed in Close) and:
func (r *conInputReader) waitInput() error {
	event, err := windows.WaitForMultipleObjects(
		[]windows.Handle{r.conin, r.cancelEvent}, false, windows.INFINITE)
	switch event {
	case windows.WAIT_OBJECT_0:
		return nil // input available
	case windows.WAIT_OBJECT_0 + 1:
		return cancelreader.ErrCanceled
	}
	...
}

// streamData: replace time.Sleep(10 * time.Millisecond) with cc.waitInput()
```

Details in the attached patch (52 lines, two files, no API change):

- The cancel event is manual-reset, so a `Cancel` that races with the wait is never lost;
  shutdown still also calls `CancelIoEx` as today.
- If the event cannot be created, `waitInput` falls back to the current 10 ms sleep.
- If the handle is ever signaled while `PeekConsoleInput` returns no records (the
  Windows Terminal quirk mentioned in `poll_windows.go`), the loop sleeps 10 ms before
  waiting again, so the worst case is today's behavior, never a busy loop.

### Verified

- `go test ./...` in ultraviolet passes on Windows with the patch.
- Keys are delivered and the program exits cleanly (the cancel path), in every run.
- Idle CPU drops 3.5–13x. The remainder (~0.15 s per 20 s) was not investigated.
- Latency: the measurements were dominated by noise on the test machine (the same build
  varied 5x between runs) and show no consistent difference either way. In principle
  the wait returns as soon as input arrives, while the current loop adds up to 10 ms.

### Not verified

- Mouse, focus, and resize events with the patch (only keyboard input was exercised).
- Windows 10 conhost and legacy console mode (tested on Windows 11 / ConPTY only).
- A real Windows Terminal window (the tests drive a ConPTY directly).
- The `poll_windows.go` quirk (spurious wakeups in Windows Terminal) was not reproduced;
  the back-off covers it but it would be good if someone who has seen it could test.

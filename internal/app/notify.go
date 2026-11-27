package app

import (
	"os/exec"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// When a long job or command finishes while the terminal is in the background, bc
// notifies: through the terminal (OSC 9 and OSC 777, which many terminals turn into a
// desktop notification, plus BEL, which flashes the taskbar or marks the tab) and through
// the system (a toast on Windows, osascript on macOS, notify-send elsewhere).

// notifyAfter is the shortest job worth a notification.
var notifyAfter = 10 * time.Second

// notifySystem shows a system notification; tests replace it.
var notifySystem = func(title, body string) {
	switch runtime.GOOS {
	case "windows":
		ps, err := exec.LookPath("powershell")
		if err != nil {
			return
		}
		script := `[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
$t = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
$x = $t.GetElementsByTagName('text')
$x.Item(0).AppendChild($t.CreateTextNode($env:BC_NOTIFY_TITLE)) > $null
$x.Item(1).AppendChild($t.CreateTextNode($env:BC_NOTIFY_BODY)) > $null
$id = '{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe'
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($id).Show([Windows.UI.Notifications.ToastNotification]::new($t))`
		cmd := exec.Command(ps, "-NoProfile", "-NonInteractive", "-Command", script)
		// The text travels in the environment, never inside the script.
		cmd.Env = append(cmd.Environ(), "BC_NOTIFY_TITLE="+title, "BC_NOTIFY_BODY="+body)
		_ = cmd.Start()
		go func() { _ = cmd.Wait() }()
	case "darwin":
		cmd := exec.Command("osascript", "-e", `on run argv
display notification (item 2 of argv) with title (item 1 of argv)
end run`, title, body)
		_ = cmd.Start()
		go func() { _ = cmd.Wait() }()
	default:
		if bin, err := exec.LookPath("notify-send"); err == nil {
			cmd := exec.Command(bin, "--app-name=bc", title, body)
			_ = cmd.Start()
			go func() { _ = cmd.Wait() }()
		}
	}
}

// notifyDone notifies about a finished job that ran for took, unless the user is looking.
func (m *model) notifyDone(took time.Duration, body string) tea.Cmd {
	mode := strings.ToLower(m.cfg.Notify)
	if mode == "off" || took < notifyAfter || m.focused {
		return nil
	}
	title := "bc"
	clean := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == ';' {
			return ' '
		}
		return r
	}, safeName(body))
	if mode != "terminal" {
		notifySystem(title, clean)
	}
	if mode == "system" {
		return nil
	}
	// "bc: " first, so a message starting with a digit is never read as an OSC 9;4 progress
	// or 9;9 folder report.
	return tea.Raw("\x1b]9;bc: " + clean + "\x07" + "\x1b]777;notify;" + title + ";" + clean + "\x07" + "\a")
}

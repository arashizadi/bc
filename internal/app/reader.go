package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/archive"
	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/integration"
	"github.com/arashizadi/bc/internal/safeexec"
	"github.com/charmbracelet/x/ansi"
)

// Readers (see internal/integration/reader.go) show text without editing it. In previews
// they run in the background and bc shows what they print; in read-only mode they take
// over the terminal like an editor.

// lookReader finds a reader program; tests replace it so that none runs by accident.
var lookReader = lookTool

const (
	readerTimeout   = 5 * time.Second
	readerMaxOutput = 4 << 20
	// readerMaxFile is the largest file md-reader opens.
	readerMaxFile = 32 << 20
)

// textRenderer turns text into the lines to show at a width, off the UI goroutine. by is
// the program that did it ("" for bc itself), and err why the configured one did not.
type textRenderer func(text string, width int, dark bool) (lines []string, by string, err error)

// rendererFor returns how the text of a file called name is rendered in previews, or nil
// when it is shown as it is. path is the file on this computer, if it is one.
func (m model) rendererFor(name, path string) textRenderer {
	r := integration.PreviewReader(m.cfg.Readers, name)
	argv := r.Argv
	if path == "" && usesPath(argv) {
		argv = nil // the program wants a file, but this text came from elsewhere
	}
	builtin := richBuilt && isMarkdownName(name)
	if len(argv) == 0 && !builtin {
		return nil
	}
	return func(text string, width int, dark bool) ([]string, string, error) {
		var failed error
		by := ""
		if len(argv) > 0 {
			by = programName(argv[0])
			lines, err := runPreviewReader(argv, name, path, text, width, dark)
			if err == nil && len(lines) > 0 {
				return lines, by, nil
			}
			if err != nil && (r.Configured || !errors.Is(err, exec.ErrNotFound)) {
				failed = err
			} else {
				by = "" // bc does it, and there is nothing to report
			}
		}
		if builtin {
			if lines, err := renderMarkdown(text, width, dark); err == nil && len(lines) > 0 {
				return lines, by, failed
			}
		}
		return nil, by, failed
	}
}

func usesPath(argv []string) bool {
	for _, a := range argv {
		if strings.Contains(a, "{path}") {
			return true
		}
	}
	return false
}

func programName(bin string) string {
	return strings.TrimSuffix(filepath.Base(strings.ReplaceAll(bin, `\`, "/")), ".exe")
}

// runPreviewReader runs a preview program and returns the lines it printed, colors only.
func runPreviewReader(argv []string, name, path, text string, width int, dark bool) ([]string, error) {
	bin, err := lookReader(argv[0])
	if err != nil {
		return nil, err
	}
	style := "light"
	if dark {
		style = "dark"
	}
	vars := map[string][]string{"path": {path}, "name": {name}, "width": {strconv.Itoa(width)}, "style": {style}}
	lines, err := previewOutput(readerTimeout, readerMaxOutput, func(cmd *exec.Cmd) {
		// Printing to a pipe usually turns colors off; bc fits them to the terminal itself.
		cmd.Env = append(os.Environ(), "CLICOLOR_FORCE=1", "COLORTERM=truecolor", "COLUMNS="+strconv.Itoa(width))
		if path != "" {
			cmd.Dir = filepath.Dir(path)
		}
		if !usesPath(argv) {
			cmd.Stdin = strings.NewReader(text)
		}
	}, bin, integration.ExpandArgs(argv[1:], vars, false)...)
	for len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[0])) == "" {
		lines = lines[1:]
	}
	return lines, err
}

// previewOutput runs a program for at most timeout and returns the first limit bytes it prints,
// as lines with nothing but color sequences left in them.
func previewOutput(timeout time.Duration, limit int, setup func(*exec.Cmd), bin string, args ...string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := safeexec.CommandContext(ctx, bin, args...)
	setup(cmd)
	cmd.WaitDelay = time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout = &limitedWriter{w: &out, n: limit}
	cmd.Stderr = &limitedWriter{w: &errOut, n: 4 << 10}
	if err := cmd.Run(); err != nil {
		if s := strings.TrimSpace(errOut.String()); s != "" {
			err = fmt.Errorf("%w: %s", err, firstLine(s))
		} else if ctx.Err() != nil {
			err = fmt.Errorf("stopped after %s", timeout)
		}
		return nil, err
	}
	text := strings.TrimRight(strings.ReplaceAll(out.String(), "\r\n", "\n"), "\n")
	var lines []string
	for l := range strings.SplitSeq(text, "\n") {
		lines = append(lines, compactSGR(keepSGR(l)))
	}
	return lines, nil
}

// readOnlyCommand is the reader that opens a local file read-only. cmd is nil when that is
// left to the editor or the system.
func (m model) readOnlyCommand(path string) (cmd *exec.Cmd, terminal bool, err error) {
	term, window := integration.ViewReaders(m.cfg.Readers, path)
	if term.Any && !readableText(path) {
		return nil, false, nil
	}
	for i, r := range []integration.Reader{term, window} {
		if len(r.Argv) == 0 {
			continue
		}
		bin, lookErr := lookReader(r.Argv[0])
		if lookErr == nil {
			vars := map[string][]string{"path": {path}, "name": {filepath.Base(path)}}
			return safeexec.Command(bin, integration.ExpandArgs(r.Argv[1:], vars, true)...), i == 0, nil
		}
		if r.Configured {
			err = errors.New(uiText("m_err_reader_missing", map[string]any{"Program": r.Argv[0]}, r.Argv[0]+" is not installed"))
		}
	}
	return nil, false, err
}

// readableText reports whether md-reader can show a file.
func readableText(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > readerMaxFile {
		return false
	}
	head, err := readFileHead(path, 8<<10)
	utf16 := bytes.HasPrefix(head, []byte("\xff\xfe")) || bytes.HasPrefix(head, []byte("\xfe\xff"))
	return err == nil && (utf16 || isLikelyText(head))
}

// openInReader opens a local file read-only in its reader. ok is false when the editor or
// the system has to do it.
func (m *model) openInReader(path string) (cmd tea.Cmd, ok bool, err error) {
	c, terminal, err := m.readOnlyCommand(path)
	if c == nil {
		return nil, err != nil, err
	}
	if terminal {
		name := programName(c.Path)
		return tea.ExecProcess(c, func(err error) tea.Msg { return editorDoneMsg{Path: path, Err: err, Reader: name} }), true, nil
	}
	return nil, true, startDetached("", append([]string{c.Path}, c.Args[1:]...)...)
}

// configuredReaders lists the programs named under "readers:", for doctor.
func configuredReaders(rules map[string]config.ReaderRule) []string {
	var out []string
	for _, r := range rules {
		for _, argv := range [][]string{r.Preview, r.Terminal, r.Command} {
			if len(argv) > 0 && argv[0] != integration.DefaultReader && argv[0] != integration.BuiltinReader && argv[0] != integration.EditorReader {
				out = append(out, argv[0])
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// copyFromArchiveCmd copies a text file out of an archive to a private temp folder in the
// background; it is opened read-only when it is there. Other files are refused: without a
// reader the system would open them, which runs programs.
func copyFromArchiveCmd(p string) tea.Cmd {
	return func() tea.Msg {
		msg := remoteDownloadedMsg{Remote: p}
		a, inner, ok := parseArcPath(p)
		if !ok {
			msg.Err = errors.New("invalid archive path")
			return msg
		}
		dir, err := os.MkdirTemp("", "bc-archive-")
		if err != nil {
			msg.Err = err
			return msg
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		name := path.Base(inner)
		msg.Local = filepath.Join(dir, name)
		if _, msg.Err = archive.Extract(ctx, a, []string{inner}, dir, nil); msg.Err == nil && !readableText(msg.Local) {
			msg.Err = errors.New(uiText("m_err_archive_not_text", map[string]any{"Name": safeName(name)}, name+" is not a text file"))
		}
		if msg.Err != nil {
			_ = os.RemoveAll(dir)
		}
		return msg
	}
}

package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/integration"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/safeexec"
)

// Bulk rename (Alt+N) renames the selected items of one folder with a pattern, showing
// every old -> new name before anything changes:
//
//	template   Holiday-{n:3}{ext}     {name} stem, {ext} extension with its dot, {n} counter
//	                                   ({n:3} zero-padded), {date} modification date, {parent}
//	sed style  s/IMG_(\d+)/photo-$1/  regular expression on the whole name, flag i ignores case
//
// Alt+Shift+N writes the names to a file, opens it in $EDITOR, and renames line by line.
// Renames go through temporary names, so swaps and cycles (a->b, b->a) work, and nothing
// changes if any new name is invalid, duplicated, or taken by another item.

type renamePair struct {
	from, to string // full paths
	err      string // why this rename cannot happen
}

func (m *model) bulkRenameItems() ([]string, error) {
	p := m.active()
	if !filepath.IsAbs(p.Path) {
		return nil, errors.New(uiText("m_err_bulk_local", nil, "Bulk rename works in local folders"))
	}
	var items []string
	for _, s := range m.operablePaths() {
		if filepath.Dir(s) == filepath.Clean(p.Path) {
			items = append(items, s)
		}
	}
	if len(items) == 0 {
		return nil, errors.New(uiText("m_err_bulk_nothing", nil, "Select the items to rename"))
	}
	return items, nil
}

func (m *model) openBulkRename() {
	items, err := m.bulkRenameItems()
	if err != nil {
		m.status = err.Error()
		return
	}
	m.bulkItems = items
	m.openPrompt(prompt.KindBulkRename, m.bulkTitle(""), "{name}{ext}")
}

// bulkTitle renders the preview for the current pattern.
func (m *model) bulkTitle(pattern string) string {
	pairs, perr := planRename(m.bulkItems, pattern)
	lines := []string{uiText("m_title_bulk_rename", map[string]any{"Count": len(m.bulkItems)}, "Bulk rename")}
	if perr != nil {
		lines = append(lines, "  ⚠ "+perr.Error())
	}
	for i, pr := range pairs {
		if i == 12 {
			lines = append(lines, uiText("m_delete_more", map[string]any{"Count": len(pairs) - 12}, "..."))
			break
		}
		mark := "→"
		if pr.err != "" {
			mark = "✗"
		}
		line := "  " + filepath.Base(pr.from) + "  " + mark + "  " + filepath.Base(pr.to)
		if pr.err != "" {
			line += "   (" + pr.err + ")"
		}
		lines = append(lines, line)
	}
	lines = append(lines, "", uiText("bulk_help", nil, "{name} {ext} {n} {n:3} {date} {parent}  ·  s/regex/replacement/i"))
	return strings.Join(lines, "\n")
}

// refreshBulkPreview updates the preview after the pattern changed.
func (m *model) refreshBulkPreview() {
	if m.prompts.Kind == prompt.KindBulkRename && m.prompts.Input != m.bulkLast {
		m.bulkLast = m.prompts.Input
		m.prompts.Title = m.bulkTitle(m.prompts.Input)
	}
}

var placeholder = regexp.MustCompile(`\{(name|ext|n|date|parent)(?::(\d+))?\}`)

// planRename computes the new names for items under pattern and marks problems.
func planRename(items []string, pattern string) ([]renamePair, error) {
	var apply func(i int, p string) (string, error)
	if re, repl, ok, err := parseSed(pattern); ok {
		if err != nil {
			return nil, err
		}
		apply = func(_ int, p string) (string, error) { return re.ReplaceAllString(filepath.Base(p), repl), nil }
	} else {
		apply = func(i int, p string) (string, error) {
			base := filepath.Base(p)
			ext := filepath.Ext(base)
			if fi, err := os.Stat(p); err == nil && fi.IsDir() {
				ext = ""
			}
			stem := strings.TrimSuffix(base, ext)
			if stem == "" { // ".bashrc" is all name
				stem, ext = base, ""
			}
			var date string
			if fi, err := os.Stat(p); err == nil {
				date = fi.ModTime().Format("2006-01-02")
			}
			return placeholder.ReplaceAllStringFunc(pattern, func(tok string) string {
				g := placeholder.FindStringSubmatch(tok)
				switch g[1] {
				case "name":
					return stem
				case "ext":
					return ext
				case "date":
					return date
				case "parent":
					return filepath.Base(filepath.Dir(p))
				}
				width, _ := strconv.Atoi(g[2])
				return fmt.Sprintf("%0*d", width, i+1)
			}), nil
		}
	}
	return checkPlan(items, func(i int) (string, error) { return apply(i, items[i]) }), nil
}

// parseSed recognizes "s/regex/replacement/flags" (any delimiter after the s).
func parseSed(p string) (*regexp.Regexp, string, bool, error) {
	if len(p) < 4 || p[0] != 's' {
		return nil, "", false, nil
	}
	d := p[1]
	if d == ' ' || d == '{' || (d >= 'a' && d <= 'z') || (d >= 'A' && d <= 'Z') || (d >= '0' && d <= '9') {
		return nil, "", false, nil
	}
	parts := strings.Split(p[2:], string(d))
	if len(parts) != 3 && d != '/' {
		return nil, "", false, nil // a template that starts with "s-" or "s_"
	}
	if len(parts) != 3 {
		return nil, "", true, errors.New(uiText("m_err_bulk_sed", nil, "use s/regex/replacement/ (flags: i)"))
	}
	expr := parts[0]
	if strings.Contains(parts[2], "i") {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, "", true, fmt.Errorf("invalid regex: %w", err)
	}
	return re, parts[1], true, nil
}

// checkPlan builds the pairs and marks invalid, duplicate, or taken names.
func checkPlan(items []string, newName func(i int) (string, error)) []renamePair {
	pairs := make([]renamePair, len(items))
	moving := map[string]bool{}
	for _, it := range items {
		moving[compareKey(it)] = true
	}
	seen := map[string]int{}
	for i, it := range items {
		pairs[i].from = it
		name, err := newName(i)
		if err != nil {
			pairs[i].err = err.Error()
			pairs[i].to = it
			continue
		}
		pairs[i].to = filepath.Join(filepath.Dir(it), name)
		if err := validateName(name, localNamesAreWindows()); err != nil {
			pairs[i].err = err.Error()
			continue
		}
		key := compareKey(pairs[i].to)
		if j, dup := seen[key]; dup {
			pairs[i].err = uiText("m_err_bulk_dup", map[string]any{"Name": filepath.Base(items[j])}, "same new name as another item")
			continue
		}
		seen[key] = i
		if !moving[key] && exists(pairs[i].to) {
			pairs[i].err = uiText("m_err_bulk_taken", nil, "an item with that name already exists")
		}
	}
	return pairs
}

// applyRename performs a checked plan through temporary names (so swaps work).
func (m *model) applyRename(pairs []renamePair) error {
	var todo []renamePair
	for _, pr := range pairs {
		if pr.err != "" {
			return errors.New(filepath.Base(pr.from) + ": " + pr.err)
		}
		if pr.from != pr.to {
			todo = append(todo, pr)
		}
	}
	if len(todo) == 0 {
		return errors.New(uiText("m_err_bulk_unchanged", nil, "No names change"))
	}
	if err := renameAll(todo); err != nil {
		return err
	}
	done := make([][2]string, len(todo))
	for i, pr := range todo {
		done[i] = [2]string{pr.from, pr.to}
	}
	m.pushUndo(undoRec{kind: undoRename, pairs: done})
	return nil
}

// renameAll renames every pair or none. It goes through temporary names, so names can be
// swapped; when a step fails, everything is put back the same way.
func renameAll(todo []renamePair) error {
	stamp := time.Now().UnixNano()
	temps := make([]string, len(todo))
	restore := func(n int, cause error) error { // temps[:n] back to their first names
		for i := range n {
			if err := ops.RenamePath(temps[i], todo[i].from); err != nil {
				cause = fmt.Errorf("%w (%s is now at %s: %w)", cause, todo[i].from, temps[i], err)
			}
		}
		return cause
	}
	for i, pr := range todo {
		temps[i] = filepath.Join(filepath.Dir(pr.from), fmt.Sprintf(".bc-rename-%d-%d", stamp, i))
		if err := ops.RenamePath(pr.from, temps[i]); err != nil {
			return restore(i, err)
		}
	}
	for i, pr := range todo {
		if err := ops.RenamePath(temps[i], pr.to); err != nil {
			// The new names given so far may be the old names of others: free them all
			// before anything goes back.
			for j := range i {
				if rerr := ops.RenamePath(todo[j].to, temps[j]); rerr != nil {
					err = fmt.Errorf("%w (and %s could not be renamed back: %w)", err, todo[j].to, rerr)
				}
			}
			return restore(len(todo), err)
		}
	}
	return nil
}

func (m *model) submitBulkRename(pattern string) {
	pairs, err := planRename(m.bulkItems, pattern)
	if err == nil {
		err = m.applyRename(pairs)
	}
	m.bulkItems, m.bulkLast = nil, ""
	if err != nil {
		m.status = uiText("m_status_bulk_failed", map[string]any{"Error": err.Error()}, "Bulk rename: "+err.Error())
		return
	}
	m.status = uiText("m_status_bulk_done", map[string]any{"Count": len(pairs)}, "Renamed")
	m.refreshAll()
}

type bulkEditedMsg struct {
	file  string
	items []string
	err   error
}

// bulkRenameInEditor writes the names to a file and opens $EDITOR on it.
func (m *model) bulkRenameInEditor() tea.Cmd {
	items, err := m.bulkRenameItems()
	if err != nil {
		m.status = err.Error()
		return nil
	}
	f, err := os.CreateTemp("", "bc-rename-*.txt")
	if err != nil {
		m.status = err.Error()
		return nil
	}
	for _, it := range items {
		fmt.Fprintln(f, filepath.Base(it))
	}
	f.Close()
	ed, ok := integration.EditorFor(f.Name(), false)
	if !ok || !ed.Terminal {
		fields := integration.ConfiguredEditor()
		if len(fields) == 0 {
			_ = os.Remove(f.Name())
			m.status = uiText("m_err_bulk_editor", nil, "Set $EDITOR to rename in an editor")
			return nil
		}
		ed.Cmd = safeexec.Command(fields[0], append(fields[1:], f.Name())...)
	}
	name := f.Name()
	return tea.ExecProcess(ed.Cmd, func(err error) tea.Msg { return bulkEditedMsg{file: name, items: items, err: err} })
}

func (m *model) handleBulkEdited(msg bulkEditedMsg) {
	defer os.Remove(msg.file)
	if msg.err != nil {
		m.status = uiText("m_status_bulk_failed", map[string]any{"Error": msg.err.Error()}, "Bulk rename: "+msg.err.Error())
		return
	}
	b, err := os.ReadFile(msg.file)
	if err != nil {
		m.status = err.Error()
		return
	}
	var names []string
	for l := range strings.Lines(strings.ReplaceAll(string(b), "\r\n", "\n")) {
		if l = strings.TrimRight(l, "\n"); l != "" {
			names = append(names, l)
		}
	}
	if len(names) != len(msg.items) {
		m.status = uiText("m_err_bulk_lines", map[string]any{"Want": len(msg.items), "Got": len(names)}, "The file must keep one line per item")
		return
	}
	pairs := checkPlan(msg.items, func(i int) (string, error) { return names[i], nil })
	if err := m.applyRename(pairs); err != nil {
		m.status = uiText("m_status_bulk_failed", map[string]any{"Error": err.Error()}, "Bulk rename: "+err.Error())
		return
	}
	m.status = uiText("m_status_bulk_done", map[string]any{"Count": len(pairs)}, "Renamed")
	m.refreshAll()
}

package app

import (
	"context"
	"errors"
	"fmt"
	stdfs "io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arash/bc/internal/atomicfile"
	"github.com/arash/bc/internal/backup"
	"github.com/arash/bc/internal/config"
	"github.com/arash/bc/internal/fs"
	"github.com/arash/bc/internal/journal"
	"github.com/arash/bc/internal/ops"
	"github.com/arash/bc/internal/prompt"
)

type searchHit struct {
	Path  string
	Line  int
	Col   int
	Text  string
	Start int
	End   int
	IsDir bool // name-search hit on a folder
}

var errSearchStop = errors.New("search stop")

type searchResultsMsg struct {
	Seq          int
	Results      []searchHit
	Partial      bool
	Err          error
	CloudSkipped int // online-only files left out (searching them would download them)
}

func (m *model) openSearchPrompt() {
	m.searchFocus = 0
	m.searchQuery = ""
	m.searchQueryCur = 0
	m.searchQuerySel = -1
	m.searchReplace = ""
	m.searchReplaceCur = 0
	m.searchReplaceSel = -1
	m.searchResults = nil
	m.searchSelected = 0
	m.searchPreview = ""
	m.searchMode = false
	m.searchReqSeq = 0
	m.openPrompt(prompt.KindSearch, "Search / Find / Replace", "")
	m.status = uiText("st_search_scope_current_folder_and_child_fi", nil, "Search scope: current folder and child files")
}

func (m *model) searchMoveSelection(delta int) {
	if len(m.searchResults) == 0 {
		return
	}
	m.searchSelected += delta
	if m.searchSelected < 0 {
		m.searchSelected = 0
	}
	if m.searchSelected >= len(m.searchResults) {
		m.searchSelected = len(m.searchResults) - 1
	}
	m.updateSearchPreview()
}

func (m *model) searchJumpToFirst() {
	if len(m.searchResults) == 0 {
		return
	}
	m.searchSelected = 0
	m.updateSearchPreview()
}

func (m *model) searchJumpToLast() {
	if len(m.searchResults) == 0 {
		return
	}
	m.searchSelected = len(m.searchResults) - 1
	m.updateSearchPreview()
}

func (m *model) updateSearchPreview() {
	if len(m.searchResults) == 0 || m.searchSelected < 0 || m.searchSelected >= len(m.searchResults) {
		m.searchPreview = ""
		return
	}
	h := m.searchResults[m.searchSelected]
	text := h.Text
	start := h.Start
	end := h.End
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	if end > len(text) {
		end = len(text)
	}
	const window = 80
	left := max(0, start-window)
	right := min(len(text), end+window)
	before := text[left:start]
	match := text[start:end]
	after := text[end:right]
	if left > 0 {
		before = "..." + before
	}
	if right < len(text) {
		after = after + "..."
	}
	m.searchPreview = before + "[" + match + "]" + after
}

func (m *model) addSearchRune(runes []rune) {
	if len(runes) == 0 {
		return
	}
	switch m.searchFocus {
	case 1:
		m.searchReplace += string(runes)
	default:
		m.searchQuery += string(runes)
		m.refreshSearchResults()
	}
}

func (m *model) searchBackspace() {
	switch m.searchFocus {
	case 1:
		if len(m.searchReplace) > 0 {
			m.searchReplace = m.searchReplace[:len(m.searchReplace)-1]
		}
	default:
		if len(m.searchQuery) > 0 {
			m.searchQuery = m.searchQuery[:len(m.searchQuery)-1]
			m.refreshSearchResults()
		}
	}
}

func (m *model) refreshSearchResults() {
	query := strings.TrimSpace(m.searchQuery)
	m.searchResults = nil
	m.searchSelected = 0
	m.searchPreview = ""
	if query == "" {
		m.status = uiText("st_type_to_search", nil, "Type to search")
		return
	}
	results, partial, err := runSearch(m.active().Path, query, m.searchOptions())
	if err != nil {
		m.status = uiText("st_search_failed", map[string]any{"Value": err.Error()}, "Search failed: "+err.Error())
		return
	}
	m.searchResults = results
	m.updateSearchPreview()
	if partial {
		m.status = uiText("m_status_search_matched_partial", map[string]any{"Count": len(m.searchResults)}, "Search matched")
		return
	}
	m.status = uiText("m_status_search_matched", map[string]any{"Count": len(m.searchResults)}, "Search matched")
}

// searchOptions selects what F3 searches. Names and contents are separate modes (RFC §8.5).
type searchOptions struct {
	Names bool // match file/folder names instead of file contents
	Regex bool // treat the query as a regular expression
	Case  bool // match case exactly (default: ignore case)
}

func (m model) searchOptions() searchOptions {
	return searchOptions{Names: m.searchByName, Regex: m.searchRegex, Case: m.searchCase}
}

// searchMatcher compiles the query: a regex in regex mode, otherwise a literal (or a glob
// for name searches such as "*.go"). Case is ignored unless opts.Case is set.
func searchMatcher(query string, opts searchOptions) (*regexp.Regexp, error) {
	flags := "(?i)"
	if opts.Case {
		flags = ""
	}
	switch {
	case opts.Regex:
		re, err := regexp.Compile(flags + query)
		if err != nil {
			return nil, fmt.Errorf("invalid regex: %w", err)
		}
		return re, nil
	case opts.Names && isGlob(query):
		return regexp.Compile(flags + "^" + globToRegex(query) + "$")
	}
	return regexp.Compile(flags + regexp.QuoteMeta(query))
}

// replaceIn replaces every match of re in text: regex mode expands $1-style references,
// literal mode inserts the replacement as typed.
func replaceIn(re *regexp.Regexp, text, replacement string, regex bool) string {
	if regex {
		return re.ReplaceAllString(text, replacement)
	}
	return re.ReplaceAllLiteralString(text, replacement)
}

// writeEdited replaces path's content after keeping a backup of the old content in set;
// the write is atomic and keeps the file's permissions.
func writeEdited(set *backup.Set, path string, old, content []byte) error {
	if set != nil {
		if err := set.Add(path, old); err != nil {
			return err
		}
	}
	perm := os.FileMode(0o644)
	if fi, err := os.Stat(path); err == nil {
		perm = fi.Mode().Perm()
	}
	return atomicfile.WriteFile(path, content, perm)
}

// newBackupSet starts a backup set for an edit (nil, with no error, if there is nowhere to
// keep it: the edit still runs, journaled without a backup).
func newBackupSet(label string) *backup.Set {
	dir, err := config.Dir()
	if err != nil {
		return nil
	}
	root := filepath.Join(dir, "backups")
	backup.Prune(root, 50, 30*24*time.Hour)
	set, err := backup.New(root, label)
	if err != nil {
		return nil
	}
	return set
}

// globToRegex converts a shell glob (*, ?) into an anchored-ready regex body.
func globToRegex(g string) string {
	var b strings.Builder
	for _, r := range g {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	return b.String()
}

var skippedSearchDirs = map[string]bool{".git": true, "node_modules": true, ".idea": true, ".vscode": true}

func runSearchResults(root, query string) ([]searchHit, bool, error) {
	return runSearch(root, query, searchOptions{})
}

// runSearch walks root recursively. Content mode reports matching lines of text files up to
// 2 MB; name mode reports matching file and folder names. Both stop at 500 hits or when the
// time budget runs out, reporting partial=true.
func runSearch(root, query string, opts searchOptions) ([]searchHit, bool, error) {
	matcher, err := searchMatcher(query, opts)
	if err != nil {
		return nil, false, err
	}
	budget := 650 * time.Millisecond
	if opts.Names {
		budget = 2 * time.Second
	}
	deadline := time.Now().Add(budget)
	if opts.Names {
		return searchNames(root, matcher, deadline)
	}
	return searchContents(root, matcher, deadline)
}

const maxSearchHits = 500

// cloudSkipped counts online-only files the last content search left out.
var cloudSkipped atomic.Int64

func searchNames(root string, matcher *regexp.Regexp, deadline time.Time) ([]searchHit, bool, error) {
	results := make([]searchHit, 0, 128)
	partial := false
	walkErr := filepath.WalkDir(root, func(path string, d stdfs.DirEntry, err error) error {
		if err != nil || path == root {
			return nil
		}
		if time.Now().After(deadline) || len(results) >= maxSearchHits {
			partial = true
			return errSearchStop
		}
		if d.IsDir() && skippedSearchDirs[strings.ToLower(d.Name())] {
			return filepath.SkipDir
		}
		if loc := matcher.FindStringIndex(d.Name()); loc != nil {
			results = append(results, searchHit{Path: path, Text: d.Name(), Start: loc[0], End: loc[1], IsDir: d.IsDir()})
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, errSearchStop) {
		return nil, false, walkErr
	}
	return results, partial, nil
}

// searchContents walks root while a bounded pool of workers reads and scans files in
// parallel (file opens dominate on Windows). A whole-file match check runs before any
// per-line work, so non-matching files cost one regex scan. Results are ordered by path
// and line, so output is deterministic despite the concurrency.
func searchContents(root string, matcher *regexp.Regexp, deadline time.Time) ([]searchHit, bool, error) {
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	paths := make(chan string, 256)
	var (
		mu      sync.Mutex
		results = make([]searchHit, 0, 128)
		partial atomic.Bool
		wg      sync.WaitGroup
	)
	cloudSkipped.Store(0)
	full := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(results) >= maxSearchHits
	}
	for range max(2, runtime.GOMAXPROCS(0)) {
		wg.Go(func() {
			for path := range paths {
				if ctx.Err() != nil || full() {
					partial.Store(true)
					continue
				}
				b, err := os.ReadFile(path)
				if err != nil || containsNUL(b) || !matcher.Match(b) {
					continue
				}
				var hits []searchHit
				n := 0
				for line := range strings.Lines(string(b)) {
					n++
					line = strings.TrimRight(line, "\r\n")
					if loc := matcher.FindStringIndex(line); loc != nil {
						hits = append(hits, searchHit{Path: path, Line: n, Col: loc[0] + 1, Text: line, Start: loc[0], End: loc[1]})
					}
				}
				mu.Lock()
				results = append(results, hits...)
				mu.Unlock()
			}
		})
	}
	walkErr := filepath.WalkDir(root, func(path string, d stdfs.DirEntry, err error) error {
		if err != nil || path == root {
			return nil
		}
		if ctx.Err() != nil || full() {
			partial.Store(true)
			return errSearchStop
		}
		if d.IsDir() {
			if skippedSearchDirs[strings.ToLower(d.Name())] {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 2*1024*1024 {
			return nil
		}
		if fs.IsCloudOnly(info) {
			cloudSkipped.Add(1) // searching it would download it
			return nil
		}
		select {
		case paths <- path:
		case <-ctx.Done():
			partial.Store(true)
			return errSearchStop
		}
		return nil
	})
	close(paths)
	wg.Wait()
	if walkErr != nil && !errors.Is(walkErr, errSearchStop) {
		return nil, false, walkErr
	}
	slices.SortFunc(results, func(a, b searchHit) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return a.Line - b.Line
	})
	if len(results) > maxSearchHits {
		results = results[:maxSearchHits]
		partial.Store(true)
	}
	return results, partial.Load(), nil
}

func searchAsyncCmd(seq int, root, query string, opts searchOptions) tea.Cmd {
	return func() tea.Msg {
		results, partial, err := runSearch(root, query, opts)
		skipped := 0
		if !opts.Names {
			skipped = int(cloudSkipped.Load())
		}
		return searchResultsMsg{
			Seq:          seq,
			Results:      results,
			Partial:      partial,
			Err:          err,
			CloudSkipped: skipped,
		}
	}
}

// revealPath navigates the active pane to path's folder and puts the cursor on it
// (or opens path itself when it is a folder).
func (m *model) revealPath(path string, isDir bool) {
	if isDir {
		m.navigateTo(m.active(), path, true)
		return
	}
	m.navigateTo(m.active(), filepath.Dir(path), true)
	p := m.active()
	for i, e := range p.Entries {
		if ops.SamePath(e.Path, path) {
			p.Cursor = i
			return
		}
	}
}

func (m *model) applySearchReplaceSelected() {
	if m.searchByName {
		m.status = uiText("m_status_replace_needs_contents", nil, "Replace works on file contents (Ctrl+N switches to content search)")
		return
	}
	if !m.searchMode {
		m.status = uiText("st_enable_replace_mode_first", nil, "Enable replace mode first")
		return
	}
	if m.searchReplace == "" {
		m.status = uiText("st_replace_text_is_empty", nil, "Replace text is empty")
		return
	}
	if len(m.searchResults) == 0 || m.searchSelected < 0 || m.searchSelected >= len(m.searchResults) {
		m.status = uiText("st_no_selected_match", nil, "No selected match")
		return
	}
	h := m.searchResults[m.searchSelected]
	b, err := os.ReadFile(h.Path)
	if err != nil {
		m.status = uiText("st_replace_failed", map[string]any{"Value": err.Error()}, "Replace failed: "+err.Error())
		return
	}
	lines := strings.Split(string(b), "\n")
	if h.Line-1 < 0 || h.Line-1 >= len(lines) {
		m.status = uiText("st_replace_failed_stale_result", nil, "Replace failed: stale result")
		return
	}
	line := lines[h.Line-1]
	if h.Start < 0 || h.End > len(line) || h.Start >= h.End {
		m.status = uiText("st_replace_failed_stale_result", nil, "Replace failed: stale result")
		return
	}
	replacement := m.searchReplace
	if m.searchRegex {
		// Expand $1-style references against this very match in the full line, so anchors
		// and lookarounds see the same context the search did.
		re, err := searchMatcher(m.searchQuery, m.searchOptions())
		if err != nil {
			m.status = uiText("st_replace_failed", map[string]any{"Value": err.Error()}, "Replace failed: "+err.Error())
			return
		}
		found := false
		for _, loc := range re.FindAllStringSubmatchIndex(line, -1) {
			if loc[0] == h.Start && loc[1] == h.End {
				replacement = string(re.ExpandString(nil, m.searchReplace, line, loc))
				found = true
				break
			}
		}
		if !found {
			m.status = uiText("st_replace_failed_stale_result", nil, "Replace failed: stale result")
			return
		}
	}
	lines[h.Line-1] = line[:h.Start] + replacement + line[h.End:]
	set := newBackupSet("replace")
	if err := writeEdited(set, h.Path, b, []byte(strings.Join(lines, "\n"))); err != nil {
		m.status = uiText("st_replace_failed", map[string]any{"Value": err.Error()}, "Replace failed: "+err.Error())
		return
	}
	m.recordReplace(set, []string{h.Path}, 1)
	m.refreshSearchResults()
	m.status = uiText("st_replaced_1_match", nil, "Replaced 1 match")
}

// recordReplace journals a content edit with the backup that can undo it.
func (m *model) recordReplace(set *backup.Set, files []string, matches int) {
	e := journal.Entry{Kind: "replace", Status: journal.StatusOK, Done: matches, Total: matches, Paths: files}
	if set != nil {
		e.Backup = set.Dir
	}
	m.record(e)
}

// replacePlan is what a replace-all will change, computed by the first Ctrl+A and shown
// in the search window until the second Ctrl+A applies it (any other change discards it).
type replacePlan struct {
	signature string
	files     []string
	counts    map[string]int
	total     int
	samples   []string // "file:line  before → after"
	partial   bool     // the search stopped early; files it did not reach are not included
}

func (m *model) applySearchReplaceAll() {
	if m.searchByName {
		m.status = uiText("m_status_replace_needs_contents", nil, "Replace works on file contents (Ctrl+N switches to content search)")
		return
	}
	if !m.searchMode {
		m.status = uiText("st_enable_replace_mode_first", nil, "Enable replace mode first")
		return
	}
	query := strings.TrimSpace(m.searchQuery)
	if query == "" || m.searchReplace == "" {
		m.status = uiText("st_search_replace_text_required", nil, "Search/replace text required")
		return
	}
	// The same matcher as the search (regex mode, case setting): replace what was found.
	matcher, err := searchMatcher(query, m.searchOptions())
	if err != nil {
		m.status = err.Error()
		return
	}
	files := make([]string, 0)
	seen := map[string]struct{}{}
	for _, h := range m.searchResults {
		if _, ok := seen[h.Path]; !ok {
			seen[h.Path] = struct{}{}
			files = append(files, h.Path)
		}
	}
	opts := m.searchOptions()
	signature := fmt.Sprintf("%s\x00%s\x00%v\x00%s", query, m.searchReplace, opts, strings.Join(files, "\x00"))
	if m.replacePlan == nil || m.replacePlan.signature != signature {
		m.replacePlan = buildReplacePlan(signature, files, matcher, m.searchReplace, opts.Regex, m.searchPartial)
		m.status = uiText("m_status_replace_all_confirm", map[string]any{"Matches": m.replacePlan.total, "Files": len(m.replacePlan.files)}, "Press Ctrl+A again to replace in all files")
		return
	}
	plan := m.replacePlan
	m.replacePlan = nil
	set := newBackupSet("replace")
	updated, fileEdits, failed, changed := 0, 0, 0, 0
	var edited []string
	for _, f := range plan.files {
		b, err := os.ReadFile(f)
		if err != nil {
			failed++
			continue
		}
		content := string(b)
		count := len(matcher.FindAllStringIndex(content, -1))
		if count != plan.counts[f] {
			changed++ // edited since the preview: left alone rather than surprise anyone
			continue
		}
		if err := writeEdited(set, f, b, []byte(replaceIn(matcher, content, m.searchReplace, opts.Regex))); err != nil {
			failed++
			continue
		}
		updated += count
		fileEdits++
		edited = append(edited, f)
	}
	if fileEdits > 0 {
		m.recordReplace(set, edited, updated)
	}
	m.refreshSearchResults()
	m.status = uiText("m_status_replaced", map[string]any{"Matches": updated, "Files": fileEdits, "Failed": failed, "Changed": changed}, "Replaced")
}

// buildReplacePlan counts every occurrence in each file and keeps a few sample edits.
func buildReplacePlan(signature string, files []string, re *regexp.Regexp, replacement string, regex, partial bool) *replacePlan {
	plan := &replacePlan{signature: signature, counts: map[string]int{}, partial: partial}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil || containsNUL(b) {
			continue
		}
		n := len(re.FindAllStringIndex(string(b), -1))
		if n == 0 {
			continue
		}
		plan.files = append(plan.files, f)
		plan.counts[f] = n
		plan.total += n
		if len(plan.samples) >= 6 {
			continue
		}
		line := 0
		for l := range strings.Lines(string(b)) {
			line++
			l = strings.TrimRight(l, "\r\n")
			if !re.MatchString(l) {
				continue
			}
			plan.samples = append(plan.samples, fmt.Sprintf("%s:%d  %s  →  %s", filepath.Base(f), line,
				strings.TrimSpace(l), strings.TrimSpace(replaceIn(re, l, replacement, regex))))
			if len(plan.samples) >= 6 {
				break
			}
		}
	}
	return plan
}

// foldMatcher returns a case-insensitive literal matcher whose match offsets refer to the
// original text (lowercasing first can change byte lengths and misplace edits).
func foldMatcher(query string) *regexp.Regexp {
	return regexp.MustCompile("(?i)" + regexp.QuoteMeta(query))
}

func replaceCaseInsensitive(text, old, new string) string {
	if old == "" {
		return text
	}
	return foldMatcher(old).ReplaceAllLiteralString(text, new)
}

func containsNUL(b []byte) bool {
	return slices.Contains(b, 0)
}

func (m *model) openCommandHistory() {
	all := m.collectCommandHistory()
	if len(all) == 0 {
		m.status = uiText("st_no_command_history", nil, "No command history")
		return
	}
	m.cmdHistAll = all
	m.cmdHistFilter = ""
	m.applyCommandHistoryFilter()
	if len(m.prompts.Options) == 0 {
		m.status = uiText("st_no_command_history", nil, "No command history")
		return
	}
	m.openConfirm(prompt.KindCmdHistory, uiText("m_title_command_history", nil, "Command History"), m.prompts.Options, 0)
}

func (m *model) collectCommandHistory() []string {
	base := make([]string, 0, len(m.cmdHistory)+len(m.active().HistoryBack)+len(m.active().HistoryForward)+2)
	base = append(base, m.active().Path)
	base = append(base, m.cmdHistory...)
	for _, v := range slices.Backward(m.active().HistoryBack) {
		base = append(base, v)
	}
	for _, v := range slices.Backward(m.active().HistoryForward) {
		base = append(base, v)
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(base))
	for _, p := range base {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func (m *model) handleCommandHistoryTypeAhead(runes []rune) {
	if len(runes) == 0 || !m.prompts.ConfirmMode || m.prompts.Kind != prompt.KindCmdHistory {
		return
	}
	m.cmdHistFilter += strings.ToLower(string(runes))
	m.applyCommandHistoryFilter()
}

func (m *model) handleCommandHistoryBackspace() {
	if !m.prompts.ConfirmMode || m.prompts.Kind != prompt.KindCmdHistory {
		return
	}
	if len(m.cmdHistFilter) == 0 {
		return
	}
	m.cmdHistFilter = m.cmdHistFilter[:len(m.cmdHistFilter)-1]
	m.applyCommandHistoryFilter()
}

func (m *model) applyCommandHistoryFilter() {
	filter := strings.ToLower(strings.TrimSpace(m.cmdHistFilter))
	opts := make([]string, 0, len(m.cmdHistAll))
	paths := make([]string, 0, len(m.cmdHistAll))
	for _, p := range m.cmdHistAll {
		if filter != "" && !strings.Contains(strings.ToLower(p), filter) {
			continue
		}
		opts = append(opts, p)
		paths = append(paths, p)
	}
	m.cmdHistPaths = paths
	if len(opts) == 0 {
		opts = []string{"(no matches)"}
		m.cmdHistPaths = []string{""}
	}
	sel := 0
	if m.prompts.Selected >= 0 && m.prompts.Selected < len(opts) {
		sel = m.prompts.Selected
	}
	m.prompts.Options = opts
	m.prompts.Selected = min(sel, len(opts)-1)
	if filter == "" {
		m.status = uiText("st_open_history", nil, "Open history")
	} else {
		m.status = uiText("st_history_filter", map[string]any{"Value": filter}, "History filter: "+filter)
	}
}

func (m *model) resolvePathInput(input string) (string, error) {
	raw := strings.TrimSpace(input)
	if raw == "" {
		return "", fmt.Errorf("empty path")
	}
	if strings.HasPrefix(raw, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		raw = filepath.Join(home, strings.TrimPrefix(raw, "~"))
	}
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(m.active().Path, raw)
	}
	return filepath.Abs(raw)
}

func (m *model) pushCmdHistory(path string) {
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	if len(m.cmdHistory) > 0 && m.cmdHistory[0] == path {
		return
	}
	m.cmdHistory = append([]string{path}, m.cmdHistory...)
	if len(m.cmdHistory) > 200 {
		m.cmdHistory = m.cmdHistory[:200]
	}
}

func (m *model) autocompleteQuickCD() {
	if !m.prompts.Active() || m.prompts.Kind != prompt.KindQuickCD {
		return
	}
	seed := m.prompts.Input
	sep := string(filepath.Separator)
	raw := strings.TrimSpace(seed)
	if raw == "" {
		raw = m.active().Path + sep
	}

	baseInput := raw
	prefix := ""
	if !strings.HasSuffix(raw, "/") && !strings.HasSuffix(raw, "\\") {
		baseInput = filepath.Dir(raw)
		if baseInput == "." {
			baseInput = ""
		}
		prefix = filepath.Base(raw)
	}

	baseAbs, err := m.resolvePathInput(baseInput)
	if err != nil {
		m.status = uiText("st_autocomplete_path_error", map[string]any{"Value": err.Error()}, "Autocomplete path error: "+err.Error())
		return
	}
	entries, err := os.ReadDir(baseAbs)
	if err != nil {
		m.status = uiText("st_autocomplete_path_error", map[string]any{"Value": err.Error()}, "Autocomplete path error: "+err.Error())
		return
	}

	matches := make([]string, 0, 16)
	lp := strings.ToLower(prefix)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if lp != "" && !strings.HasPrefix(strings.ToLower(e.Name()), lp) {
			continue
		}
		matches = append(matches, filepath.Join(baseAbs, e.Name())+sep)
	}
	sort.Strings(matches)
	if len(matches) == 0 {
		m.status = uiText("st_no_path_completion_matches", nil, "No path completion matches")
		return
	}

	if seed == m.quickCDSeed && len(m.quickCDMatches) == len(matches) {
		same := true
		for i := range matches {
			if matches[i] != m.quickCDMatches[i] {
				same = false
				break
			}
		}
		if same {
			m.quickCDIndex = (m.quickCDIndex + 1) % len(matches)
		} else {
			m.quickCDMatches = matches
			m.quickCDIndex = 0
		}
	} else {
		m.quickCDMatches = matches
		m.quickCDIndex = 0
	}

	next := m.quickCDMatches[m.quickCDIndex]
	m.setPromptInput(next)
	m.quickCDSeed = next
	m.status = uiText("st_path_completion", nil, "Path completion")
}

// rerunSearch restarts the async search after a mode change.
func (m *model) rerunSearch() tea.Cmd {
	m.replacePlan = nil
	m.status = uiText("m_status_search_mode", map[string]any{"Names": m.searchByName, "Regex": m.searchRegex}, "Search mode changed")
	q := strings.TrimSpace(m.searchQuery)
	if q == "" {
		return nil
	}
	m.searchReqSeq++
	return searchAsyncCmd(m.searchReqSeq, m.active().Path, q, m.searchOptions())
}

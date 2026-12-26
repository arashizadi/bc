package app

import (
	"context"
	"errors"
	"fmt"
	stdfs "io/fs"
	"os"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/atomicfile"
	"github.com/arashizadi/bc/internal/backup"
	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/journal"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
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

// searchable reports whether F3 can search the folder p shows: only folders on this
// computer can be read.
func searchable(p *pane) bool {
	return p.Path != myComputerPath && !strings.Contains(p.Path, "://") && !strings.HasPrefix(p.Path, kubeScheme) && !isArcPath(p.Path)
}

func (m *model) openSearchPrompt() {
	if !searchable(m.active()) {
		m.status = uiText("st_search_local_only", nil, "Search works in folders on this computer; copy the files here first")
		return
	}
	m.searchFocus = 0
	m.searchQuery = ""
	m.searchQueryCur = 0
	m.searchQuerySel = -1
	m.searchReplace = ""
	m.searchReplaceCur = 0
	m.searchReplaceSel = -1
	m.searchResults = nil
	m.searchSelected = 0
	m.searchMode = false
	m.searchReqSeq++ // a late answer to an earlier search is not for this window
	m.searchPartial = false
	m.replacePlan = nil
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
}

func (m *model) searchJumpToFirst() {
	if len(m.searchResults) == 0 {
		return
	}
	m.searchSelected = 0
}

func (m *model) searchJumpToLast() {
	if len(m.searchResults) == 0 {
		return
	}
	m.searchSelected = len(m.searchResults) - 1
}

// searchQueryChanged starts the search for what is typed now.
func (m *model) searchQueryChanged() tea.Cmd {
	m.searchReqSeq++ // answers to earlier queries are outdated, also when nothing is typed
	q := strings.TrimSpace(m.searchQuery)
	if q == "" {
		m.searchResults = nil
		m.searchSelected = 0
		m.status = uiText("st_type_to_search", nil, "Type to search")
		return nil
	}
	return searchAsyncCmd(m.searchReqSeq, m.active().Path, q, m.searchOptions())
}

func (m *model) refreshSearchResults() {
	m.searchReqSeq++ // these results replace whatever is still on its way
	query := strings.TrimSpace(m.searchQuery)
	m.searchResults = nil
	m.searchSelected = 0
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
	m.searchPartial = partial
	if partial {
		m.status = uiText("m_status_search_matched_partial", map[string]any{"Count": len(m.searchResults)}, "Search matched")
		return
	}
	m.status = uiText("m_status_search_matched", map[string]any{"Count": len(m.searchResults)}, "Search matched")
}

// searchOptions selects what F3 searches. Names and contents are separate modes (RFC §8.5).
type searchOptions struct {
	Names   bool   // match file/folder names instead of file contents
	Regex   bool   // treat the query as a regular expression
	Case    bool   // match case exactly (default: ignore case)
	Backend string // content search: "auto", "rg", or "builtin"
}

func (m model) searchOptions() searchOptions {
	return searchOptions{Names: m.searchByName, Regex: m.searchRegex, Case: m.searchCase, Backend: m.cfg.SearchBackend}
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

// cutEOL splits a line from its line ending.
func cutEOL(line string) (text, eol string) {
	text = strings.TrimSuffix(line, "\n")
	text = strings.TrimSuffix(text, "\r")
	return text, line[len(text):]
}

// Searching works line by line, so replacing does too: ^ and $ mean the same in both, and
// a match never swallows a line ending.

func countInLines(re *regexp.Regexp, content string) int {
	n := 0
	for line := range strings.Lines(content) {
		text, _ := cutEOL(line)
		n += len(re.FindAllStringIndex(text, -1))
	}
	return n
}

func replaceInLines(re *regexp.Regexp, content, replacement string, regex bool) string {
	var b strings.Builder
	b.Grow(len(content))
	for line := range strings.Lines(content) {
		text, eol := cutEOL(line)
		b.WriteString(replaceIn(re, text, replacement, regex))
		b.WriteString(eol)
	}
	return b.String()
}

// wholeFileCheck reports whether re can be tried on a whole file first, to skip files
// without a match. That is wrong for ^, $ and the like, which mean the line here.
func wholeFileCheck(re *regexp.Regexp) bool {
	tree, err := syntax.Parse(re.String(), syntax.Perl)
	return err == nil && !anchored(tree)
}

func anchored(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText:
		return true
	}
	return slices.ContainsFunc(re.Sub, anchored)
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
	if err := atomicfile.WriteFile(path, content, perm); err != nil {
		return err
	}
	if set != nil {
		return set.Edited(path, content)
	}
	return nil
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

// runSearch walks root recursively. Content mode reports matching lines of text files up to
// 2 MB; name mode reports matching file and folder names. Both stop at 500 hits or when the
// time budget runs out, reporting partial=true.
func runSearch(root, query string, opts searchOptions) ([]searchHit, bool, error) {
	hits, partial, _, err := runSearchCounting(root, query, opts)
	return hits, partial, err
}

// runSearchCounting is runSearch that also counts the online-only files it left out.
func runSearchCounting(root, query string, opts searchOptions) (hits []searchHit, partial bool, cloudSkipped int, err error) {
	matcher, err := searchMatcher(query, opts)
	if err != nil {
		return nil, false, 0, err
	}
	budget := 650 * time.Millisecond
	if opts.Names {
		budget = 2 * time.Second
	}
	deadline := time.Now().Add(budget)
	if opts.Names {
		hits, partial, err = searchNames(root, matcher, deadline)
		return hits, partial, 0, err
	}
	// ripgrep would download every online-only file it reads.
	if opts.Backend != "builtin" && !inCloudFolder(root) {
		if hits, partial, ok := searchRipgrep(root, query, opts, 2*time.Second); ok {
			return hits, partial, 0, nil
		}
	}
	return searchContents(root, matcher, deadline)
}

const maxSearchHits = 500

// inCloudFolder reports whether root is in the OneDrive folder of this computer.
func inCloudFolder(root string) bool {
	for _, v := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
		dir := os.Getenv(v)
		if dir == "" {
			continue
		}
		if rel, err := filepath.Rel(strings.ToLower(dir), strings.ToLower(root)); err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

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
func searchContents(root string, matcher *regexp.Regexp, deadline time.Time) ([]searchHit, bool, int, error) {
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	paths := make(chan string, 256)
	var (
		mu      sync.Mutex
		results = make([]searchHit, 0, 128)
		partial atomic.Bool
		wg      sync.WaitGroup
	)
	cloudSkipped := 0 // only the walk below changes it
	quick := wholeFileCheck(matcher)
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
				if err != nil || containsNUL(b) || quick && !matcher.Match(b) {
					continue
				}
				var hits []searchHit
				n := 0
				for line := range strings.Lines(string(b)) {
					n++
					line, _ = cutEOL(line)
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
			cloudSkipped++ // searching it would download it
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
		return nil, false, 0, walkErr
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
	return results, partial.Load(), cloudSkipped, nil
}

func searchAsyncCmd(seq int, root, query string, opts searchOptions) tea.Cmd {
	return func() tea.Msg {
		results, partial, skipped, err := runSearchCounting(root, query, opts)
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
	line, cr := cutEOL(lines[h.Line-1])
	if h.Start < 0 || h.End > len(line) || h.Start >= h.End {
		m.status = uiText("st_replace_failed_stale_result", nil, "Replace failed: stale result")
		return
	}
	replacement := m.searchReplace
	// The match must still be there: the file may have changed since the search. $1-style
	// references expand against this very match in the full line, so anchors see the same
	// context the search did.
	re, err := searchMatcher(strings.TrimSpace(m.searchQuery), m.searchOptions())
	if err != nil {
		m.status = uiText("st_replace_failed", map[string]any{"Value": err.Error()}, "Replace failed: "+err.Error())
		return
	}
	found := false
	for _, loc := range re.FindAllStringSubmatchIndex(line, -1) {
		if loc[0] == h.Start && loc[1] == h.End {
			if m.searchRegex {
				replacement = string(re.ExpandString(nil, m.searchReplace, line, loc))
			}
			found = true
			break
		}
	}
	if !found {
		m.status = uiText("st_replace_failed_stale_result", nil, "Replace failed: stale result")
		return
	}
	lines[h.Line-1] = line[:h.Start] + replacement + line[h.End:] + cr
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
		m.pushUndo(undoRec{kind: undoReplace, dir: set.Dir})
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
		count := countInLines(matcher, content)
		if count != plan.counts[f] {
			changed++ // edited since the preview: left alone rather than surprise anyone
			continue
		}
		if err := writeEdited(set, f, b, []byte(replaceInLines(matcher, content, m.searchReplace, opts.Regex))); err != nil {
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
		n := countInLines(re, string(b))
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
			l, _ = cutEOL(l)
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
	_, last := utf8.DecodeLastRuneInString(m.cmdHistFilter)
	m.cmdHistFilter = m.cmdHistFilter[:len(m.cmdHistFilter)-last]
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
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		raw = filepath.Join(home, strings.TrimPrefix(raw, "~"))
	}
	raw = driveRoot(raw)
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(m.active().Path, raw)
	}
	return filepath.Abs(raw)
}

// driveRoot turns "D:" into "D:\". Windows takes the bare name for the current folder of
// that drive, which nobody means.
func driveRoot(p string) string {
	if v := filepath.VolumeName(p); v != "" && v == p {
		return p + string(filepath.Separator)
	}
	return p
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
	if strings.TrimSpace(m.searchQuery) == "" {
		return nil
	}
	return m.searchQueryChanged()
}

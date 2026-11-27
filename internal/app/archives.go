package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arash/bc/internal/archive"
	"github.com/arash/bc/internal/fs"
	"github.com/arash/bc/internal/ops"
)

// Archives open like folders: Enter on a .zip, .tar, .tar.gz or .tar.bz2 shows its
// contents ("arc://<archive>|<inner folder>"). Files inside can be previewed and copied
// out (they are extracted to a staging folder and then copied with the usual merge and
// conflict rules); archives are read-only, so moving, renaming, deleting or creating inside
// them is refused. Alt+E extracts the archive under the cursor into a new folder next to
// it, and Alt+Z zips the selection.

const arcScheme = "arc://"

var errArchiveReadOnly = errors.New("archives are read-only here: copy items out instead")

func arcPath(archivePath, inner string) string {
	return arcScheme + archivePath + "|" + strings.Trim(inner, "/")
}

func parseArcPath(p string) (archivePath, inner string, ok bool) {
	rest, ok := strings.CutPrefix(p, arcScheme)
	if !ok {
		return "", "", false
	}
	a, in, ok := strings.Cut(rest, "|")
	return a, in, ok
}

func isArcPath(p string) bool { return strings.HasPrefix(p, arcScheme) }

// loadArchivePane lists an archive folder (in the background when the archive is slow to
// read, like a large .tar.gz that has to be decompressed to be listed).
func (m *model) loadArchivePane(p *pane) {
	a, inner, ok := parseArcPath(p.Path)
	if !ok {
		p.Error = "invalid archive path"
		return
	}
	showHidden, mode, asc := m.cfg.ShowHidden, m.sortModes[m.sortIndex], m.cfg.SortAsc
	ch := make(chan listing, 1)
	go func() {
		entries, err := archive.List(a, inner)
		var out []fs.Entry
		for _, e := range entries {
			name := path.Base(e.Name)
			if !showHidden && strings.HasPrefix(name, ".") {
				continue
			}
			out = append(out, fs.Entry{
				Name: name, Path: arcPath(a, e.Name), IsDir: e.IsDir, Size: e.Size, ModTime: e.ModTime,
				Ext: strings.ToLower(filepath.Ext(name)),
			})
		}
		fs.SortEntries(out, mode, asc)
		ch <- listing{entries: out, err: err}
	}()
	timer := time.NewTimer(localListBudget)
	defer timer.Stop()
	select {
	case l := <-ch:
		m.applyArchiveListing(p, l)
	case <-timer.C:
		p.Loading = true
		path := p.Path
		m.pendingCmds = append(m.pendingCmds, func() tea.Msg { return archiveListedMsg{Path: path, L: <-ch} })
	}
}

type archiveListedMsg struct {
	Path string
	L    listing
}

func (m *model) applyArchiveListed(msg archiveListedMsg) {
	for i := range m.panes {
		if m.panes[i].Path == msg.Path {
			m.applyArchiveListing(&m.panes[i], msg.L)
		}
	}
}

func (m *model) applyArchiveListing(p *pane, l listing) {
	p.Loading = false
	a, inner, _ := parseArcPath(p.Path)
	if l.err != nil {
		p.Error, p.Entries = l.err.Error(), nil
		return
	}
	p.Error = ""
	up := fs.Entry{Name: "..", Path: filepath.Dir(a), IsDir: true}
	if inner != "" {
		up.Path = arcPath(a, path.Dir(inner))
		if path.Dir(inner) == "." {
			up.Path = arcPath(a, "")
		}
	}
	entries := []fs.Entry{up}
	for _, e := range l.entries {
		if m.passesFilters(p, e.Name, e.IsDir) {
			entries = append(entries, e)
		}
	}
	p.Entries = entries
	p.Cursor = min(p.Cursor, len(p.Entries)-1)
	selectPending(p)
}

// openArchivePreview shows a file inside an archive.
func (m *model) openArchivePreview(p string) tea.Cmd {
	a, inner, ok := parseArcPath(p)
	if !ok {
		return nil
	}
	b, err := archive.ReadFile(a, inner, 256<<10)
	if err != nil {
		m.status = uiText("st_preview_failed", map[string]any{"Value": err.Error()}, "Preview failed: "+err.Error())
		return nil
	}
	content := uiText("preview_binary_hint", nil, "(binary file preview not available)")
	text := isLikelyText(b)
	if text {
		content = string(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")))
	}
	m.openPreviewText(p, path.Base(inner), safeLines(content),
		[]string{uiText("preview_meta_path", map[string]any{"Value": safeName(a + " › " + inner)}, "Path: "+inner)})
	if !text && isImageExt(strings.ToLower(path.Ext(inner))) && m.previewMediaOn && m.previewImageOn {
		opts := m.probeOptions()
		if lines, info, err := renderImageBytes(b, opts.Cols, opts.Rows, opts.Dark); err == nil {
			m.previewLines, m.previewMode = lines, previewImage
			m.previewMeta = append(m.previewMeta, "Image: "+info)
		}
		return nil
	}
	return m.startRichPreview(path.Base(inner), m.previewReqSeq, text)
}

// executeArchiveTask copies items out of an archive: they are extracted into a staging
// folder, then copied to the target with the normal merge and conflict rules.
func (w *model) executeArchiveTask(t ops.Task, ctl ops.Control) error {
	if t.Type != ops.TaskCopy {
		return errArchiveReadOnly
	}
	if isArcPath(t.Target) {
		return errArchiveReadOnly
	}
	byArchive := map[string][]string{}
	var order []string
	for _, s := range t.Sources {
		a, inner, ok := parseArcPath(s)
		if !ok {
			return fmt.Errorf("not an archive item: %s", s)
		}
		if _, seen := byArchive[a]; !seen {
			order = append(order, a)
		}
		byArchive[a] = append(byArchive[a], inner)
	}
	for _, a := range order {
		stage, err := os.MkdirTemp("", "bc-extract-")
		if err != nil {
			return err
		}
		err = archive.Extract(ctl.Ctx, a, byArchive[a], stage, func(done, total int64) {
			if ctl.Progress != nil {
				ctl.Progress(ops.Progress{Current: a, DoneBytes: done, TotalBytes: total})
			}
		})
		if err == nil {
			var staged []string
			entries, _ := os.ReadDir(stage)
			for _, e := range entries {
				staged = append(staged, filepath.Join(stage, e.Name()))
			}
			err = ops.ExecuteTaskWithControl(ops.Task{Type: ops.TaskCopy, Sources: staged, Target: t.Target, ConflictPolicy: t.ConflictPolicy}, ops.Control{
				Ctx: ctl.Ctx, Pause: ctl.Pause, Progress: ctl.Progress, Ask: ctl.Ask, Verify: ctl.Verify,
			})
		}
		_ = os.RemoveAll(stage)
		if err != nil {
			if ctl.Ctx != nil && ctl.Ctx.Err() != nil {
				return ops.ErrCanceled
			}
			return err
		}
		if ctl.Done != nil {
			for _, s := range t.Sources {
				if strings.HasPrefix(s, arcScheme+a+"|") {
					ctl.Done(s)
				}
			}
		}
	}
	return nil
}

// extractHere extracts the archive under the cursor into a new folder next to it.
func (m *model) extractHere() {
	e, ok := m.currentEntry()
	if !ok || e.IsDir || !archive.Supported(e.Name) || isArcPath(e.Path) || !filepath.IsAbs(e.Path) {
		m.status = uiText("m_status_extract_pick", nil, "Put the cursor on a .zip, .tar, .tar.gz or .tar.bz2 file")
		return
	}
	dst := freeFolder(filepath.Join(filepath.Dir(e.Path), archiveStem(e.Name)))
	m.startJob("direct", []ops.Task{{ID: newTaskID(), Type: ops.TaskExtract, Sources: []string{e.Path}, Target: dst}})
}

// compressSelection zips the selected items (or the cursor item) into the current folder.
func (m *model) compressSelection() {
	p := m.active()
	if !filepath.IsAbs(p.Path) {
		m.status = uiText("m_status_compress_local", nil, "Zip works on local folders")
		return
	}
	sources := m.operablePaths()
	if len(sources) == 0 {
		m.status = uiText("m_status_nothing_selected", nil, "Nothing selected")
		return
	}
	name := "Archive"
	if len(sources) == 1 {
		name = strings.TrimSuffix(filepath.Base(sources[0]), filepath.Ext(sources[0]))
	}
	dst := freeFile(filepath.Join(p.Path, name+".zip"))
	m.startJob("direct", []ops.Task{{ID: newTaskID(), Type: ops.TaskZip, Sources: sources, Target: dst}})
}

// executeArchiveJob runs extract and zip tasks on the worker.
func executeArchiveJob(t ops.Task, ctl ops.Control) error {
	ctx := ctl.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	progress := func(done, total int64) {
		if ctl.Progress != nil {
			ctl.Progress(ops.Progress{Current: t.Target, DoneBytes: done, TotalBytes: total})
		}
	}
	var err error
	switch t.Type {
	case ops.TaskExtract:
		err = archive.Extract(ctx, t.Sources[0], nil, t.Target, progress)
		if err != nil {
			_ = os.RemoveAll(t.Target) // a fresh folder: nothing of the user's is in it
		}
	case ops.TaskZip:
		err = archive.Zip(ctx, t.Sources, t.Target, progress)
	}
	if err != nil {
		if ctx.Err() != nil {
			return ops.ErrCanceled
		}
		return err
	}
	if ctl.Done != nil {
		for _, s := range t.Sources {
			ctl.Done(s)
		}
	}
	return nil
}

func archiveStem(name string) string {
	n := name
	for _, ext := range []string{".tar.gz", ".tar.bz2", ".tgz", ".tbz2", ".tbz", ".tar", ".zip", ".jar"} {
		if strings.HasSuffix(strings.ToLower(n), ext) {
			return n[:len(n)-len(ext)]
		}
	}
	return n
}

func freeFolder(p string) string { return freeFile(p) }

func freeFile(p string) string {
	if !exists(p) {
		return p
	}
	dir, base := filepath.Split(p)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; ; i++ {
		c := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if !exists(c) {
			return c
		}
	}
}

package app

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/journal"
)

// A job cut short (crash, power cut, killed terminal) can leave bc's hidden staging items
// next to its destinations:
//
//	.name.bc-old-<pid>-<n>   the destination moved aside while an overwrite swapped in
//	.name.bc-new-<pid>-<n>   new content (or, for a move on one drive, the source itself)
//	                         that was never swapped in
//
// On the next launch bc finds the jobs that started but never finished in the journal and
// makes these items visible again under clear names. Nothing is deleted.

var stagingName = regexp.MustCompile(`^\.(.+)\.bc-(old|new)-(\d+)-\d+$`)

// recoveredMsg reports the startup check for interrupted jobs.
type recoveredMsg struct {
	Jobs  int
	Items []string // new names of recovered staging items
}

// recoverCmd checks, off the UI goroutine, for jobs a previous run did not finish.
func (m *model) recoverCmd() tea.Cmd {
	j := m.journal
	if j == nil {
		return nil
	}
	return func() tea.Msg {
		jobs, err := j.Unfinished(processAlive)
		if err != nil || len(jobs) == 0 {
			return recoveredMsg{}
		}
		dirs := map[string]bool{}
		until := time.Now().Add(30 * time.Second)
		for _, e := range jobs {
			for _, t := range e.Tasks {
				if t.Target != "" && !strings.HasPrefix(t.Target, "ssh://") {
					dirs[t.Target] = true
				}
				for _, s := range t.Sources {
					if !strings.HasPrefix(s, "ssh://") {
						dirs[filepath.Dir(s)] = true
					}
					// Merging a folder stages files next to their places inside it.
					if t.Target != "" && !strings.HasPrefix(t.Target, "ssh://") && !t.Type.IsDelete() {
						stagingDirs(filepath.Join(t.Target, path.Base(filepath.ToSlash(s))), dirs, until)
					}
				}
			}
		}
		var items []string
		for d := range dirs {
			items = append(items, recoverStaging(d)...)
		}
		// Close each job in the journal so the notice appears once; history keeps them.
		for _, e := range jobs {
			_ = j.Append(journal.Entry{ID: e.ID, Kind: e.Kind, Source: e.Source, Status: journal.StatusInterrupted,
				Error: "bc stopped before this job finished", Total: e.Total, Tasks: e.Tasks, Paths: e.Paths})
		}
		return recoveredMsg{Jobs: len(jobs), Items: items}
	}
}

// stagingDirs adds the folders below root that hold staging items to dirs.
func stagingDirs(root string, dirs map[string]bool, until time.Time) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if time.Now().After(until) {
			return filepath.SkipAll
		}
		if err == nil && stagingName.MatchString(d.Name()) {
			dirs[filepath.Dir(p)] = true
			if d.IsDir() {
				return filepath.SkipDir
			}
		}
		return nil
	})
}

func (m *model) handleRecovered(msg recoveredMsg) {
	if msg.Jobs == 0 {
		return
	}
	m.status = uiText("m_status_recovered", map[string]any{"Jobs": msg.Jobs, "Items": len(msg.Items)},
		fmt.Sprintf("%d operation(s) were interrupted last time; see Ctrl+Y", msg.Jobs))
	if len(msg.Items) > 0 {
		m.refreshAll()
	}
}

// recoverStaging renames the staging items of dead bc processes in dir and returns their
// new paths: a moved-aside destination goes back to its name when that is free (the swap
// never finished) or becomes "name (previous)"; unswapped content becomes "name (recovered)".
func recoverStaging(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		g := stagingName.FindStringSubmatch(e.Name())
		if g == nil {
			continue
		}
		pid, _ := strconv.Atoi(g[3])
		if pid == os.Getpid() || processAlive(pid) {
			continue // a running bc owns it
		}
		from := filepath.Join(dir, e.Name())
		base := filepath.Join(dir, g[1])
		to := ""
		switch {
		case g[2] == "old" && !exists(base):
			to = base
		case g[2] == "old":
			to = labeled(base, "previous")
		default:
			to = labeled(base, "recovered")
		}
		if err := os.Rename(from, to); err == nil {
			out = append(out, to)
		}
	}
	return out
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// labeled returns "name (label).ext", or "name (label 2).ext" and so on when taken.
func labeled(p, label string) string {
	dir, base := filepath.Split(p)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem, ext = base, ""
	}
	for i := 1; ; i++ {
		l := label
		if i > 1 {
			l = label + " " + strconv.Itoa(i)
		}
		c := filepath.Join(dir, stem+" ("+l+")"+ext)
		if !exists(c) {
			return c
		}
	}
}

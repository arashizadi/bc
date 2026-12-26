package app

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/ops"
)

// Checksums (Alt+H): the SHA-256 of the selected files (or the one under the cursor) is
// computed in the background and shown like sha256sum's output. When a checksum file sits
// next to a file ("name.sha256", "name.sha256sum", or SHA256SUMS in the folder) the result
// is checked against it.

type checksumResult struct {
	Path, Hash string
	Expected   string // from a checksum file, "" if none
	Err        error
}

type checksumMsg struct{ Results []checksumResult }

func (m *model) checksumCmd() tea.Cmd {
	var files []string
	for _, p := range m.operablePaths() {
		if strings.HasPrefix(p, "ssh://") {
			continue
		}
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			files = append(files, p)
		}
	}
	if len(files) == 0 {
		m.status = uiText("m_status_checksum_nothing", nil, "Select local files to checksum")
		return nil
	}
	m.status = uiText("m_status_checksum_running", map[string]any{"Count": len(files)}, "Computing checksums...")
	return func() tea.Msg {
		out := make([]checksumResult, 0, len(files))
		for _, f := range files {
			h, err := ops.HashFile(context.Background(), f)
			out = append(out, checksumResult{Path: f, Hash: h, Expected: expectedChecksum(f), Err: err})
		}
		return checksumMsg{Results: out}
	}
}

// expectedChecksum looks for a published SHA-256 of path next to it.
func expectedChecksum(path string) string {
	dir, name := filepath.Split(path)
	for _, side := range []string{path + ".sha256", path + ".sha256sum"} {
		if b, err := os.ReadFile(side); err == nil {
			if f := strings.Fields(string(b)); len(f) > 0 && len(f[0]) == 64 {
				return strings.ToLower(f[0])
			}
		}
	}
	for _, list := range []string{"SHA256SUMS", "SHA256SUMS.txt", "sha256sums.txt", "checksums.txt"} {
		f, err := os.Open(filepath.Join(dir, list))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) == 2 && len(fields[0]) == 64 && strings.TrimPrefix(fields[1], "*") == name {
				f.Close()
				return strings.ToLower(fields[0])
			}
		}
		f.Close()
	}
	return ""
}

func (m *model) handleChecksums(msg checksumMsg) {
	lines := make([]string, 0, len(msg.Results)+2)
	ok, bad := 0, 0
	for _, r := range msg.Results {
		name := filepath.Base(r.Path)
		switch {
		case r.Err != nil:
			lines = append(lines, "!  "+name+": "+r.Err.Error())
		case r.Expected == "":
			lines = append(lines, r.Hash+"  "+name)
		case r.Expected == r.Hash:
			ok++
			lines = append(lines, r.Hash+"  "+name+"  ✓ "+uiText("checksum_match", nil, "matches the published checksum"))
		default:
			bad++
			lines = append(lines, r.Hash+"  "+name+"  ✗ "+uiText("checksum_mismatch", map[string]any{"Expected": r.Expected}, "does NOT match "+r.Expected))
		}
	}
	meta := []string{uiText("checksum_meta", map[string]any{"OK": ok, "Bad": bad}, "SHA-256")}
	m.openPreviewText("checksum://", uiText("m_title_checksums", nil, "SHA-256 checksums"), lines, meta)
	switch {
	case bad > 0:
		m.status = uiText("m_status_checksum_bad", map[string]any{"Count": bad}, "Checksum mismatch")
	case len(msg.Results) == 1 && msg.Results[0].Err == nil:
		m.status = "SHA-256 " + msg.Results[0].Hash
	default:
		m.status = uiText("m_status_checksum_done", map[string]any{"Count": len(msg.Results), "OK": ok}, "Checksums ready")
	}
}

package app

import (
	"bufio"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"

	"github.com/arashizadi/bc/internal/safeexec"
)

// Content search uses ripgrep when it is installed (search_backend: auto or rg): it is
// much faster on large trees and skips what .gitignore excludes. Its JSON output is read,
// so paths with colons (C:\...) parse correctly. Any failure falls back to the built-in
// search.

var lookRipgrep = func() (string, bool) {
	p, err := exec.LookPath("rg")
	return p, err == nil
}

// rgText is text in rg's output; what is not UTF-8 comes as bytes (base64).
type rgText struct {
	Text  string
	Bytes []byte
}

func (t rgText) String() string {
	if t.Bytes != nil {
		return string(t.Bytes)
	}
	return t.Text
}

type rgMessage struct {
	Type string `json:"type"`
	Data struct {
		Path       rgText `json:"path"`
		Lines      rgText `json:"lines"`
		LineNumber int    `json:"line_number"`
		Submatches []struct {
			Start int `json:"start"`
			End   int `json:"end"`
		} `json:"submatches"`
	} `json:"data"`
}

// searchRipgrep runs rg in root. ok is false when ripgrep cannot be used.
func searchRipgrep(root, query string, opts searchOptions, budget time.Duration) (hits []searchHit, partial, ok bool) {
	rg, found := lookRipgrep()
	if !found {
		return nil, false, false
	}
	args := []string{"--json", "--crlf", "--max-filesize", "2M", "--max-columns", "1000"}
	if opts.Case {
		args = append(args, "--case-sensitive")
	} else {
		args = append(args, "--ignore-case")
	}
	if !opts.Regex {
		args = append(args, "--fixed-strings")
	}
	args = append(args, "-e", query, "--", root)
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	cmd := safeexec.CommandContext(ctx, rg, args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, false
	}
	if err := cmd.Start(); err != nil {
		return nil, false, false
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var msg rgMessage
		if json.Unmarshal(sc.Bytes(), &msg) != nil || msg.Type != "match" {
			continue
		}
		line := strings.TrimRight(msg.Data.Lines.String(), "\r\n")
		h := searchHit{Path: msg.Data.Path.String(), Line: msg.Data.LineNumber, Text: line}
		if len(msg.Data.Submatches) > 0 {
			h.Start, h.End = msg.Data.Submatches[0].Start, msg.Data.Submatches[0].End
			h.Col = h.Start + 1
		}
		hits = append(hits, h)
		if len(hits) >= maxSearchHits {
			partial = true
			cancel()
			break
		}
	}
	err = cmd.Wait()
	if ctx.Err() == context.DeadlineExceeded {
		partial = true
	}
	// rg exits 1 when nothing matched; a real failure (2) falls back to the built-in search.
	if err != nil && !partial && len(hits) == 0 {
		if ee, isExit := err.(*exec.ExitError); !isExit || ee.ExitCode() != 1 {
			return nil, false, false
		}
	}
	return hits, partial, true
}

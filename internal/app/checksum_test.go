package app

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
)

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func TestChecksum_ShowsAndVerifiesAgainstSidecars(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "good.iso"), "good")
	writeFile(t, filepath.Join(root, "good.iso.sha256"), sum("good")+"  good.iso\n")
	writeFile(t, filepath.Join(root, "bad.iso"), "tampered")
	writeFile(t, filepath.Join(root, "SHA256SUMS"), sum("original")+" *bad.iso\n")
	writeFile(t, filepath.Join(root, "plain.txt"), "p")
	m := newTestModel(t, root, root)
	selectAll(&m, "good.iso", "bad.iso", "plain.txt")
	msg := msgOf[checksumMsg](t, m.checksumCmd())
	m.handleChecksums(msg)
	text := strings.Join(m.previewLines, "\n")
	for _, want := range []string{sum("good") + "  good.iso  ✓", sum("tampered") + "  bad.iso  ✗", sum("p") + "  plain.txt"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	if !strings.Contains(m.status, "do NOT match") {
		t.Fatalf("a mismatch must be loud: %q", m.status)
	}
}

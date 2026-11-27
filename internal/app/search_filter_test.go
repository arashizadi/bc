package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMatchFilterExpr_Table(t *testing.T) {
	tests := []struct {
		name, expr string
		want       bool
	}{
		{"main.go", "", true},
		{"main.go", "MAIN", true},
		{"main.go", "*.go", true},
		{"main.txt", "*.go", false},
		{"img_01.png", "img_??.png", true},
		{"Report.PDF", "^report", true},
		{"report.pdf", "(unclosed", false},
		{"a(unclosed.txt", "(unclosed", true},
	}
	for _, tt := range tests {
		if got := matchFilterExpr(tt.name, tt.expr); got != tt.want {
			t.Errorf("matchFilterExpr(%q, %q) = %v, want %v", tt.name, tt.expr, got, tt.want)
		}
	}
}

func TestReplaceCaseInsensitive_PreservesOtherBytes(t *testing.T) {
	tests := []struct{ in, old, new, want string }{
		{"Temp: 5K value=foo; other FOO", "foo", "BAR", "Temp: 5K value=BAR; other BAR"},
		{"İstanbul foo", "foo", "BAR", "İstanbul BAR"},
		{"a.b a.b", "a.b", "x", "x x"},
	}
	for _, tt := range tests {
		if got := replaceCaseInsensitive(tt.in, tt.old, tt.new); got != tt.want {
			t.Errorf("replaceCaseInsensitive(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestSearchHitsAndReplaceSelectedUseOriginalOffsets(t *testing.T) {
	root := t.TempDir()
	f := filepath.Join(root, "k.txt")
	writeFile(t, f, "KK needle tail\n")
	m := newTestModel(t, root, root)
	m.searchQuery = "NEEDLE"
	m.refreshSearchResults()
	if len(m.searchResults) != 1 {
		t.Fatalf("expected 1 hit, got %d", len(m.searchResults))
	}
	m.searchMode = true
	m.searchReplace = "pin"
	m.searchSelected = 0
	m.applySearchReplaceSelected()
	b, _ := os.ReadFile(f)
	if string(b) != "KK pin tail\n" {
		t.Fatalf("replace-selected corrupted file: %q", b)
	}
}

func TestReplaceAllNeedsSecondPress(t *testing.T) {
	root := t.TempDir()
	f := filepath.Join(root, "a.txt")
	writeFile(t, f, "foo foo")
	m := newTestModel(t, root, root)
	m.searchQuery = "foo"
	m.searchMode = true
	m.searchReplace = "bar"
	m.refreshSearchResults()
	m.applySearchReplaceAll()
	if b, _ := os.ReadFile(f); string(b) != "foo foo" {
		t.Fatalf("first press must not modify files, got %q", b)
	}
	m.applySearchReplaceAll()
	if b, _ := os.ReadFile(f); string(b) != "bar bar" {
		t.Fatalf("second press should apply, got %q", b)
	}
}

func TestRunSearch_NamesRegexAndGlob(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "src", "Main.go"), "package main // TODO fix")
	writeFile(t, filepath.Join(root, "src", "util_test.go"), "package main")
	writeFile(t, filepath.Join(root, "docs", "readme.md"), "todo: write docs")
	writeFile(t, filepath.Join(root, ".git", "main.go"), "ignored")

	hits, _, err := runSearch(root, "*.go", searchOptions{Names: true})
	if err != nil || len(hits) != 2 {
		t.Fatalf("glob name search: %d hits err=%v", len(hits), err)
	}
	hits, _, _ = runSearch(root, "src", searchOptions{Names: true})
	if len(hits) != 1 || !hits[0].IsDir {
		t.Fatalf("folder names should match: %+v", hits)
	}
	hits, _, _ = runSearch(root, `to(do|DO)\b`, searchOptions{Regex: true})
	if len(hits) != 2 {
		t.Fatalf("regex content search: %+v", hits)
	}
	if _, _, err := runSearch(root, "(", searchOptions{Regex: true}); err == nil {
		t.Fatal("invalid regex should be reported")
	}
}

func TestReplaceSelected_RegexExpandsGroups(t *testing.T) {
	root := t.TempDir()
	f := filepath.Join(root, "v.txt")
	writeFile(t, f, "version=1.2\n")
	m := newTestModel(t, root, root)
	m.searchRegex = true
	m.searchQuery = `version=(\d+)\.(\d+)`
	m.refreshSearchResults()
	m.searchMode = true
	m.searchReplace = "version=$2.$1"
	m.applySearchReplaceSelected()
	if b, _ := os.ReadFile(f); string(b) != "version=2.1\n" {
		t.Fatalf("got %q", b)
	}
}

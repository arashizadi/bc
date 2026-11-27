package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestValidateName_WindowsRules(t *testing.T) {
	bad := map[string]string{
		"":                       "empty",
		"..":                     "Invalid",
		"a/b":                    "separators",
		`a\b`:                    "separators",
		"notes:secret":           "cannot contain :",
		"what?":                  "cannot contain ?",
		"NUL":                    "reserved",
		"nul.txt":                "reserved",
		"Com1.log":               "reserved",
		"LPT¹":                   "reserved",
		"trailing. ":             "end with a space or a dot",
		"dot.":                   "end with a space or a dot",
		"tab\there":              "control",
		strings.Repeat("x", 256): "255",
	}
	for name, want := range bad {
		err := validateName(name, true)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("validateName(%q) = %v, want an error mentioning %q", name, err, want)
		}
	}
	for _, ok := range []string{"report.docx", "Console.txt", "NULL", "COM10", ".gitignore", "日本語.md", "a b.c"} {
		if err := validateName(ok, true); err != nil {
			t.Errorf("validateName(%q) = %v", ok, err)
		}
	}
}

func TestValidateName_UnixRulesAllowWindowsOnlyNames(t *testing.T) {
	for _, ok := range []string{"notes:secret", "NUL", "trailing. ", `back\slash`, "what?"} {
		if err := validateName(ok, false); err != nil {
			t.Errorf("validateName(%q, unix) = %v", ok, err)
		}
	}
	if validateName("a/b", false) == nil || validateName("nul\x00byte", false) == nil {
		t.Fatal("slashes and NUL are invalid everywhere")
	}
}

func TestValidateRelPath(t *testing.T) {
	if err := validateRelPath("docs/2026/notes.txt", true); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../escape", "a/../../b", `C:\Windows\x`, "/etc/passwd", "ok/NUL/x"} {
		if validateRelPath(bad, true) == nil {
			t.Errorf("validateRelPath(%q) should fail", bad)
		}
	}
}

func TestCreateAndRename_RejectWithPlainMessages(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows name rules")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "x")
	m := newTestModel(t, root, root)
	if _, err := m.createInPane("trailing. ", false); err == nil || !strings.Contains(err.Error(), "space or a dot") {
		t.Fatalf("create: %v", err)
	}
	cursorTo(t, &m, "a.txt")
	e := m.active().Entries[m.active().Cursor]
	if _, err := m.renameEntry(e, "con.txt"); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("rename: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal("a refused rename must leave the file")
	}
}

package app

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/arashizadi/bc/internal/fs"
)

func FuzzMatchFilterExpr(f *testing.F) {
	for _, s := range []string{"*.go", "img_??.png", "(a|b)+", "[", "\\", "plain", "^x$", ""} {
		f.Add("main.go", s)
	}
	f.Fuzz(func(t *testing.T, name, expr string) {
		_ = matchFilterExpr(name, expr) // must never panic, whatever the user types
		if !matchFilterExpr(name, "") {
			t.Fatal("an empty filter matches everything")
		}
	})
}

func FuzzGlobToRegex(f *testing.F) {
	for _, s := range []string{"*.go", "a?b", "[x]", "(", `\*`, "**"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, g string) {
		if !utf8.ValidString(g) {
			return
		}
		re, err := regexp.Compile("(?i)^" + globToRegex(g) + "$")
		if err != nil {
			t.Fatalf("glob %q produced an invalid regex: %v", g, err)
		}
		if !strings.ContainsAny(g, "*?") && !re.MatchString(g) {
			t.Fatalf("a glob without wildcards must match itself: %q", g)
		}
	})
}

func FuzzParseKubePath(f *testing.F) {
	for _, s := range []string{"kube://", "kube://ctx", "kube://ctx/ns/dep/pod", "kube://a%2Fb/ns", "kube://%zz", "kube:///x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, p string) {
		loc, ok := parseKubePath(p)
		if !ok {
			return
		}
		again, ok := parseKubePath(loc.path())
		if !ok || again != loc {
			t.Fatalf("round trip %q -> %+v -> %q -> %+v", p, loc, loc.path(), again)
		}
	})
}

func FuzzSafeName(f *testing.F) {
	for _, s := range []string{"plain", "\x1b]8;;http://x\x07y", "a\u202eb", "\xff\xfe", "tab\t", "\u009b31m"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := safeName(s)
		for _, r := range out {
			if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || isSpoofer(r) {
				t.Fatalf("safeName(%q) kept control %U", s, r)
			}
		}
		if !needsCleaning(s) && out != s {
			t.Fatal("clean text must be returned unchanged")
		}
	})
}

func FuzzKeepSGR(f *testing.F) {
	for _, s := range []string{"\x1b[31mred\x1b[0m", "\x1b]52;c;x\x07", "\x1b[2J", "\x1b", "\x1b[", "\x1bP..\x1b\\"} {
		f.Add(s)
	}
	sgr := regexp.MustCompile(`\x1b\[[0-9;:]*m`)
	f.Fuzz(func(t *testing.T, s string) {
		out := sgr.ReplaceAllString(keepSGR(s), "")
		for _, r := range out {
			if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
				t.Fatalf("keepSGR(%q) left %U outside color sequences", s, r)
			}
		}
	})
}

func FuzzNaturalCompare(f *testing.F) {
	f.Add("file2", "file10")
	f.Add("a", "A")
	f.Add("x007", "x7")
	f.Add("ä1", "a1")
	f.Fuzz(func(t *testing.T, a, b string) {
		ab, ba := fs.NaturalCompare(a, b), fs.NaturalCompare(b, a)
		if ab != -ba {
			t.Fatalf("not antisymmetric: (%q,%q)=%d, (%q,%q)=%d", a, b, ab, b, a, ba)
		}
		if (ab == 0) != (a == b) {
			t.Fatalf("only equal names may compare equal: %q %q", a, b)
		}
	})
}

func FuzzValidateName(f *testing.F) {
	for _, s := range []string{"ok.txt", "NUL", "a:b", "trail.", "", ".."} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_ = validateName(s, true)
		_ = validateName(s, false)
		_ = validateRelPath(s, true)
	})
}

func FuzzWTSettings(f *testing.F) {
	f.Add(wtSample)
	f.Add(`{"keybindings": []}`)
	f.Add(`{}`)
	f.Add("// c\n{ /* x */ \"actions\": [ ], }")
	f.Fuzz(func(t *testing.T, doc string) {
		out, err := wtUnbindKey([]byte(doc), "f11")
		if err != nil {
			return // invalid settings are refused, never rewritten
		}
		if ok, err := wtKeyUnbound(out, "f11"); err != nil || !ok {
			t.Fatalf("unbinding produced settings that are invalid or still bound (%v):\n%s", err, out)
		}
	})
}

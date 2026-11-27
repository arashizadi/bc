package export

import (
	"encoding/json/v2"
	"strings"
	"testing"
	"time"
)

func sample() Report {
	return Report{
		GeneratedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Items: []Item{
			{Name: "a|b.txt", Path: "/x/a|b.txt", Type: "file", Size: 12, Modified: "2026-01-01T00:00:00Z", Mode: "-rw-r--r--"},
			{Name: `<script>alert(1)</script>`, Path: "/x/evil", Type: "dir"},
		},
	}
}

func TestRender_AllFormats(t *testing.T) {
	for _, f := range Formats {
		out, err := Render(sample(), f.Name)
		if err != nil || len(out) == 0 {
			t.Fatalf("%s: %v", f.Name, err)
		}
		s := string(out)
		switch f.Name {
		case "json":
			var r Report
			if err := json.Unmarshal(out, &r); err != nil || len(r.Items) != 2 {
				t.Fatalf("json round trip: %v", err)
			}
		case "markdown":
			if !strings.Contains(s, `a\|b.txt`) {
				t.Fatalf("markdown must escape pipes:\n%s", s)
			}
		case "html":
			if strings.Contains(s, "<script>alert") || !strings.Contains(s, "&lt;script&gt;") {
				t.Fatalf("html must escape names:\n%s", s)
			}
		case "text":
			if !strings.Contains(s, "NAME") || !strings.Contains(s, "a|b.txt") {
				t.Fatalf("text:\n%s", s)
			}
		}
	}
	if _, err := Render(sample(), "pdf"); err == nil {
		t.Fatal("unknown format should fail")
	}
}

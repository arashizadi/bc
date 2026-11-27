package theme

import "testing"

func TestResolve_PresetsAreComplete(t *testing.T) {
	for _, name := range Names {
		tok, errs := Resolve(name, nil)
		if len(errs) != 0 {
			t.Fatalf("%s: %v", name, errs)
		}
		for key, v := range tok.fieldMap() {
			if !colorSpec.MatchString(*v) {
				t.Errorf("%s.%s has invalid color %q", name, key, *v)
			}
			if name != "terminal" && *v == "" {
				t.Errorf("%s.%s is empty", name, key)
			}
		}
	}
}

func TestResolve_OverridesAndErrors(t *testing.T) {
	tok, errs := Resolve("nope", map[string]string{"accent": "#ff00ff", "bogus": "1", "error": "red"})
	if tok.Accent != "#ff00ff" {
		t.Fatalf("override not applied: %q", tok.Accent)
	}
	if tok.Error != presets[Default].Error {
		t.Fatalf("invalid color should be ignored, got %q", tok.Error)
	}
	if len(errs) != 3 {
		t.Fatalf("expected 3 errors (preset, token, color), got %v", errs)
	}
}

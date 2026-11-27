package config

import (
	"testing"

	"go.yaml.in/yaml/v3"
)

func FuzzSetKey(f *testing.F) {
	f.Add(userConfig)
	f.Add("")
	f.Add("# only a comment\n")
	f.Add("connections: [a, b]\nx: 1\n")
	f.Add("a: {b: c}\n")
	val := &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Value: "box"}}}
	f.Fuzz(func(t *testing.T, src string) {
		out, err := setKey([]byte(src), "connections", val)
		if err != nil {
			return // files bc cannot edit safely are left alone
		}
		var doc map[string]any
		if err := yaml.Unmarshal(out, &doc); err != nil {
			t.Fatalf("edit produced invalid YAML: %v\n--- in\n%s\n--- out\n%s", err, src, out)
		}
		if _, ok := doc["connections"]; !ok {
			t.Fatalf("edited key missing:\n%s", out)
		}
	})
}

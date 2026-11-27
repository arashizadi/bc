package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/arash/bc/internal/atomicfile"
	"go.yaml.in/yaml/v3"
)

// SaveKeys writes the named top-level settings of cfg (YAML keys such as "connections"
// or "layouts") into config.yaml and leaves every other line exactly as it was, comments
// and formatting included. A key whose value is empty is removed.
//
// bc never rewrites the whole file: config.yaml belongs to the user. Environment
// overrides, defaults and derived paths held in memory are therefore never written back,
// and settings bc could not read stay as the user wrote them.
func SaveKeys(cfg Config, keys ...string) error {
	dir, err := Dir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "config.yaml")
	orig, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read config: %w", err)
	}
	var full yaml.Node
	if err := full.Encode(cfg); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	out := orig
	for _, key := range keys {
		if out, err = setKey(out, key, mappingValue(&full, key)); err != nil {
			return err
		}
	}
	if bytes.Equal(out, orig) {
		return nil
	}
	if err := atomicfile.WriteFile(path, out, 0o644); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

// mappingValue returns the value node for key in a mapping node, or nil.
func mappingValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// setKey replaces (or adds, or with val == nil removes) the top-level key in the YAML text
// src. Only that key's lines change; comments above it and everything else are untouched,
// and comments inside the old value are carried over where the structure still matches.
func setKey(src []byte, key string, val *yaml.Node) ([]byte, error) {
	text := string(src)
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	lines := strings.SplitAfter(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	var root *yaml.Node
	if strings.TrimSpace(text) != "" {
		var doc yaml.Node
		if err := yaml.Unmarshal(src, &doc); err != nil {
			return nil, fmt.Errorf("config.yaml is not valid YAML, so bc left it unchanged: %w", err)
		}
		if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 {
			root = doc.Content[0]
		}
		if root != nil && (root.Kind != yaml.MappingNode || root.Style&yaml.FlowStyle != 0) {
			return nil, errors.New("config.yaml is not a block mapping, so bc left it unchanged")
		}
	}

	start, end := -1, -1
	var oldKey, oldVal *yaml.Node
	if root != nil {
		for i := 0; i+1 < len(root.Content); i += 2 {
			if root.Content[i].Value != key {
				continue
			}
			oldKey, oldVal = root.Content[i], root.Content[i+1]
			start = oldKey.Line - 1
			end = len(lines)
			if i+2 < len(root.Content) {
				end = root.Content[i+2].Line - 1
			}
			// Blank and comment lines before the next key belong to that key.
			for end > start+1 && isBlankOrComment(lines[end-1]) {
				end--
			}
			break
		}
	}

	block := ""
	if val != nil {
		k := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
		v := val
		if oldKey != nil {
			k.LineComment = oldKey.LineComment
			graftComments(oldVal, v)
		}
		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{k, v}}); err != nil {
			return nil, fmt.Errorf("encode %s: %w", key, err)
		}
		_ = enc.Close()
		block = buf.String()
		if nl != "\n" {
			block = strings.ReplaceAll(block, "\n", nl)
		}
	}

	var out strings.Builder
	switch {
	case start >= 0:
		out.WriteString(strings.Join(lines[:start], ""))
		out.WriteString(block)
		out.WriteString(strings.Join(lines[end:], ""))
	case block == "":
		return src, nil
	default:
		out.WriteString(text)
		if text != "" && !strings.HasSuffix(text, "\n") {
			out.WriteString(nl)
		}
		out.WriteString(block)
	}
	return []byte(out.String()), nil
}

func isBlankOrComment(line string) bool {
	t := strings.TrimSpace(line)
	return t == "" || strings.HasPrefix(t, "#")
}

// graftComments copies comments from an old node tree onto a new one where mapping keys
// (or sequence positions) still match, so editing a value keeps the user's notes.
func graftComments(old, nw *yaml.Node) {
	if old == nil || nw == nil {
		return
	}
	if nw.HeadComment == "" {
		nw.HeadComment = old.HeadComment
	}
	if nw.LineComment == "" {
		nw.LineComment = old.LineComment
	}
	if nw.FootComment == "" {
		nw.FootComment = old.FootComment
	}
	switch {
	case old.Kind == yaml.MappingNode && nw.Kind == yaml.MappingNode:
		for i := 0; i+1 < len(nw.Content); i += 2 {
			for j := 0; j+1 < len(old.Content); j += 2 {
				if old.Content[j].Value == nw.Content[i].Value {
					graftComments(old.Content[j], nw.Content[i])
					graftComments(old.Content[j+1], nw.Content[i+1])
					break
				}
			}
		}
	case old.Kind == yaml.SequenceNode && nw.Kind == yaml.SequenceNode:
		for i := 0; i < len(nw.Content) && i < len(old.Content); i++ {
			graftComments(old.Content[i], nw.Content[i])
		}
	}
}

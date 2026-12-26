package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/arashizadi/bc/internal/atomicfile"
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
// src. The edit is spliced into the text so only that key's lines change; it is then
// verified (the key holds the new value and every other setting decodes exactly as
// before). If the splice cannot be verified, the document is re-encoded from its parse tree
// (comments kept, some formatting lost) and verified again; failing that, nothing changes.
func setKey(src []byte, key string, val *yaml.Node) ([]byte, error) {
	out, err := spliceKey(src, key, val)
	if err != nil {
		return nil, err
	}
	if verifyEdit(src, out, key, val) == nil {
		return out, nil
	}
	out, err = reencodeKey(src, key, val)
	if err == nil && verifyEdit(src, out, key, val) == nil {
		return out, nil
	}
	return nil, errors.New("bc could not edit config.yaml safely, so it was left unchanged")
}

// verifyEdit checks that out differs from src only in key, which now holds val.
func verifyEdit(src, out []byte, key string, val *yaml.Node) error {
	var before, after any
	if err := yaml.Unmarshal(src, &before); err != nil {
		return err
	}
	if err := yaml.Unmarshal(out, &after); err != nil {
		return err
	}
	got, has := topValue(after, key)
	if val == nil {
		if has {
			return errors.New("key still present")
		}
	} else {
		var want any
		if err := val.Decode(&want); err != nil {
			return err
		}
		if !has || !reflect.DeepEqual(got, want) {
			return errors.New("key does not hold the new value")
		}
	}
	if !reflect.DeepEqual(withoutKey(before, key), withoutKey(after, key)) {
		return errors.New("other settings changed")
	}
	return nil
}

// topValue returns the top-level key of a decoded document.
func topValue(doc any, key string) (any, bool) {
	switch m := doc.(type) {
	case map[string]any:
		v, ok := m[key]
		return v, ok
	case map[any]any:
		v, ok := m[key]
		return v, ok
	}
	return nil, false
}

// withoutKey returns a decoded document's top level without key (nil documents count as
// empty mappings).
func withoutKey(doc any, key string) map[any]any {
	out := map[any]any{}
	switch m := doc.(type) {
	case map[string]any:
		for k, v := range m {
			out[k] = v
		}
	case map[any]any:
		for k, v := range m {
			out[k] = v
		}
	case nil:
	default:
		out["\x00document"] = m
	}
	delete(out, key)
	return out
}

// reencodeKey edits the parse tree and encodes the whole document again.
func reencodeKey(src []byte, key string, val *yaml.Node) ([]byte, error) {
	var doc yaml.Node
	if len(bytes.TrimSpace(src)) > 0 {
		if err := yaml.Unmarshal(src, &doc); err != nil {
			return nil, err
		}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("config.yaml is not a mapping")
	}
	found := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != key {
			continue
		}
		found = true
		if val == nil {
			root.Content = append(root.Content[:i], root.Content[i+2:]...)
		} else {
			graftComments(root.Content[i+1], val)
			root.Content[i+1] = val
		}
		break
	}
	if !found && val != nil {
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, val)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	_ = enc.Close()
	return buf.Bytes(), nil
}

// spliceKey replaces the key's lines in the text (see setKey).
func spliceKey(src []byte, key string, val *yaml.Node) ([]byte, error) {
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
		// Match the file's own indentation of top-level keys (normally none).
		if root != nil && len(root.Content) > 0 && root.Content[0].Column > 1 {
			pad := strings.Repeat(" ", root.Content[0].Column-1)
			var b strings.Builder
			for l := range strings.Lines(block) {
				if strings.TrimSpace(l) != "" {
					b.WriteString(pad)
				}
				b.WriteString(l)
			}
			block = b.String()
		}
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
	case strings.TrimSpace(text) == "":
		out.WriteString(block) // a whitespace-only file is replaced (stray tabs would be invalid YAML)
	default:
		out.WriteString(text)
		if !strings.HasSuffix(text, "\n") {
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

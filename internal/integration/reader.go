package integration

import (
	"path/filepath"
	"strings"

	"github.com/arashizadi/bc/internal/config"
)

// Readers show text without being able to change it: in the preview window and the info
// pane, and when a file is opened read-only. md-reader is the default; "readers:" in
// config.yaml picks other programs, per file type.

// DefaultReader is the program used when no reader rule says otherwise.
const DefaultReader = "md-reader"

// Reserved names for what bc does itself.
const (
	BuiltinReader = "builtin" // preview: bc's own rendering
	EditorReader  = "editor"  // read-only mode: $VISUAL or $EDITOR in its read-only mode
)

// Reader is a program (argv with placeholders) for one purpose. A Reader without Argv
// means bc does it itself.
type Reader struct {
	Argv       []string
	Configured bool // from config.yaml, so a missing program is worth a message
	Any        bool // from the "*" rule or the default: for text files only
}

// IsMarkdown reports whether a file name has a Markdown extension.
func IsMarkdown(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown", ".mdown", ".mkd", ".mkdn", ".mdwn", ".mdx":
		return true
	}
	return false
}

// PreviewReader is the program that renders name for the preview window and the info pane.
// It gets the text on standard input unless its arguments mention {path}.
func PreviewReader(rules map[string]config.ReaderRule, name string) Reader {
	for _, k := range matchKeys(rules, name) {
		if argv := rules[k].Preview; len(argv) > 0 {
			if argv[0] == BuiltinReader {
				return Reader{Configured: true}
			}
			return Reader{Argv: argv, Configured: true}
		}
	}
	if IsMarkdown(name) {
		return Reader{Argv: []string{DefaultReader, "print", "--style", "{style}", "--width", "{width}", "-"}}
	}
	// md-reader prints other text as it is; bc's preview highlights it.
	return Reader{}
}

// ViewReaders are the programs that open path read-only, in order of preference: one that
// runs in the terminal and one with its own window. Both are empty when the editor does it.
func ViewReaders(rules map[string]config.ReaderRule, path string) (terminal, window Reader) {
	for _, k := range matchKeys(rules, path) {
		r := rules[k]
		if len(r.Terminal) == 0 && len(r.Command) == 0 {
			continue
		}
		if len(r.Terminal) > 0 && r.Terminal[0] == EditorReader {
			return Reader{Configured: true}, Reader{Configured: true}
		}
		return Reader{Argv: r.Terminal, Configured: true, Any: k == "*"}, Reader{Argv: r.Command, Configured: true, Any: k == "*"}
	}
	argv := []string{DefaultReader, "view", "{path}"}
	if !IsMarkdown(path) {
		argv = []string{DefaultReader, "view", "--source", "{path}"} // as Markdown, code would be reflowed
	}
	return Reader{Argv: argv, Any: true}, Reader{}
}

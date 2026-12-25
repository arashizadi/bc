// Package export renders item details as JSON, Markdown, HTML, or plain text (RFC K6).
package export

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"html/template"
	"strings"
	"text/tabwriter"
	"time"
)

// Item is one exported file-system entry.
type Item struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Type     string `json:"type"`
	Size     int64  `json:"size,omitzero"`
	Mode     string `json:"mode,omitzero"`
	Modified string `json:"modified,omitzero"`
}

// Report is the exported document.
type Report struct {
	GeneratedAt time.Time `json:"generated_at"`
	Global      bool      `json:"global"`
	Items       []Item    `json:"items"`
}

// Formats lists the supported formats with their file extensions, in menu order.
var Formats = []struct{ Name, Ext string }{
	{"markdown", ".md"}, {"html", ".html"}, {"json", ".json"}, {"text", ".txt"},
}

// Ext returns the file extension for format.
func Ext(format string) string {
	for _, f := range Formats {
		if f.Name == format {
			return f.Ext
		}
	}
	return ".txt"
}

// Render encodes r in the requested format.
func Render(r Report, format string) ([]byte, error) {
	switch format {
	case "json":
		return json.Marshal(r, jsontext.WithIndent("  "), jsontext.AllowInvalidUTF8(true))
	case "markdown":
		return markdown(r), nil
	case "html":
		var b bytes.Buffer
		err := htmlTemplate.Execute(&b, r)
		return b.Bytes(), err
	case "text":
		return text(r), nil
	}
	return nil, fmt.Errorf("unknown export format %q", format)
}

func markdown(r Report) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "# bc export\n\nGenerated %s · %d item(s)\n\n", r.GeneratedAt.Format(time.RFC1123), len(r.Items))
	b.WriteString("| Name | Type | Size | Modified | Mode | Path |\n|---|---|---:|---|---|---|\n")
	cell := func(s string) string { return strings.NewReplacer("|", `\|`, "\n", " ").Replace(s) }
	for _, it := range r.Items {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | `%s` |\n", cell(it.Name), it.Type, sizeText(it), it.Modified, it.Mode, strings.ReplaceAll(it.Path, "`", "'"))
	}
	return []byte(b.String())
}

func text(r Report) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "bc export — %s\n\n", r.GeneratedAt.Format(time.RFC1123))
	w := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tTYPE\tSIZE\tMODIFIED\tPATH")
	for _, it := range r.Items {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", it.Name, it.Type, sizeText(it), it.Modified, it.Path)
	}
	_ = w.Flush()
	return b.Bytes()
}

func sizeText(it Item) string {
	if it.Type == "dir" || it.Type == "remote" {
		return "-"
	}
	return fmt.Sprintf("%d", it.Size)
}

// htmlTemplate escapes every field, so file names cannot inject markup or script.
var htmlTemplate = template.Must(template.New("export").Funcs(template.FuncMap{"size": sizeText}).Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>bc export</title>
<style>body{font:14px system-ui,sans-serif;margin:2rem}table{border-collapse:collapse}td,th{padding:.3rem .6rem;border-bottom:1px solid #ddd;text-align:left}td.n{text-align:right}code{font-size:12px}</style>
</head><body><h1>bc export</h1><p>Generated {{.GeneratedAt.Format "Mon, 02 Jan 2006 15:04:05 MST"}} · {{len .Items}} item(s)</p>
<table><tr><th>Name</th><th>Type</th><th>Size</th><th>Modified</th><th>Mode</th><th>Path</th></tr>
{{range .Items}}<tr><td>{{.Name}}</td><td>{{.Type}}</td><td class="n">{{size .}}</td><td>{{.Modified}}</td><td>{{.Mode}}</td><td><code>{{.Path}}</code></td></tr>
{{end}}</table></body></html>
`))

package app

import (
	"bytes"
	"embed"
	"path/filepath"
	"strings"
	"sync"
	"text/template"
)

//go:embed i18n/*.tmpl
var i18nFS embed.FS

var (
	templateByLang  map[string]*template.Template
	currentLanguage = "en"
)

func init() {
	templateByLang = loadLanguageTemplates()
}

func setUILanguage(lang string) {
	lang = strings.TrimSpace(strings.ToLower(lang))
	if lang == "" {
		lang = "en"
	}
	currentLanguage = lang
}

// staticUI memoizes templates rendered without data (labels, hints, titles): they are
// looked up on every frame but only change with the language.
var staticUI sync.Map // language + "\x00" + name -> string

func renderUI(name string, data any) string {
	if data == nil {
		key := currentLanguage + "\x00" + name
		if v, ok := staticUI.Load(key); ok {
			return v.(string)
		}
		out := executeUI(name, nil)
		staticUI.Store(key, out)
		return out
	}
	return executeUI(name, data)
}

func executeUI(name string, data any) string {
	tpl := templateByLang[currentLanguage]
	if tpl == nil {
		tpl = templateByLang["en"]
	}
	if tpl == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := tpl.ExecuteTemplate(&buf, name, data); err != nil {
		if currentLanguage != "en" {
			if en := templateByLang["en"]; en != nil {
				buf.Reset()
				if err2 := en.ExecuteTemplate(&buf, name, data); err2 == nil {
					return buf.String()
				}
			}
		}
		return ""
	}
	return buf.String()
}

func loadLanguageTemplates() map[string]*template.Template {
	out := map[string]*template.Template{}
	entries, err := i18nFS.ReadDir("i18n")
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".tmpl" {
			continue
		}
		b, err := i18nFS.ReadFile("i18n/" + e.Name())
		if err != nil {
			continue
		}
		lang := strings.TrimSuffix(strings.ToLower(e.Name()), ".tmpl")
		tpl, err := template.New("ui-" + lang).Parse(string(b))
		if err != nil {
			continue
		}
		out[lang] = tpl
	}
	return out
}

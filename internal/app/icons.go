package app

import (
	_ "embed"
	"encoding/json/v2"
	"path/filepath"
	"strings"
)

//go:embed icons.json
var iconCatalogBytes []byte

type iconCatalog struct {
	DefaultFile string            `json:"default_file"`
	Directory   string            `json:"directory"`
	Remote      string            `json:"remote"`
	Extensions  map[string]string `json:"extensions"`
	Names       map[string]string `json:"names"`
}

var loadedIcons = loadIconCatalog()

func iconForEntry(name string, isDir bool) string {
	if strings.HasPrefix(name, "[SSH] ") {
		return loadedIcons.Remote
	}
	if isDir {
		return loadedIcons.Directory
	}
	lowerName := strings.ToLower(name)
	if icon, ok := loadedIcons.Names[lowerName]; ok {
		return icon
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	if icon, ok := loadedIcons.Extensions[ext]; ok {
		return icon
	}
	return loadedIcons.DefaultFile
}

func loadIconCatalog() iconCatalog {
	c := defaultIconCatalog()
	var decoded iconCatalog
	if err := json.Unmarshal(iconCatalogBytes, &decoded); err != nil {
		return c
	}
	if decoded.DefaultFile != "" {
		c.DefaultFile = decoded.DefaultFile
	}
	if decoded.Directory != "" {
		c.Directory = decoded.Directory
	}
	if decoded.Remote != "" {
		c.Remote = decoded.Remote
	}
	if len(decoded.Extensions) > 0 {
		c.Extensions = map[string]string{}
		for k, v := range decoded.Extensions {
			key := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(k)), ".")
			if key == "" || strings.TrimSpace(v) == "" {
				continue
			}
			c.Extensions[key] = v
		}
	}
	if len(decoded.Names) > 0 {
		c.Names = map[string]string{}
		for k, v := range decoded.Names {
			key := strings.ToLower(strings.TrimSpace(k))
			if key == "" || strings.TrimSpace(v) == "" {
				continue
			}
			c.Names[key] = v
		}
	}
	return c
}

func defaultIconCatalog() iconCatalog {
	return iconCatalog{
		DefaultFile: "📄",
		Directory:   "📁",
		Remote:      "🌐",
		Extensions:  map[string]string{"txt": "📄"},
		Names:       map[string]string{},
	}
}

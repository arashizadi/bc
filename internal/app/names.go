package app

import (
	"errors"
	"runtime"
	"strings"
	"unicode/utf8"
)

// Names are checked before an item is created or renamed, so the user gets a plain reason
// instead of a system error such as "path escapes from parent", and Windows does not
// silently change the name (it strips trailing dots and spaces).

// windowsReserved are device names Windows refuses as file names, with any extension.
var windowsReserved = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"COM¹": true, "COM²": true, "COM³": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
	"LPT¹": true, "LPT²": true, "LPT³": true,
}

// validateName checks one file or folder name (no separators). windows applies Windows
// rules; remote names on SSH hosts use the Unix rules whatever bc runs on.
func validateName(name string, windows bool) error {
	switch {
	case strings.TrimSpace(name) == "":
		return errors.New(uiText("m_err_name_empty", nil, "Name must not be empty"))
	case name == "." || name == "..":
		return errors.New(uiText("m_err_name_invalid", map[string]any{"Name": name}, "Invalid name: "+name))
	case strings.ContainsRune(name, '/') || (windows && strings.ContainsRune(name, '\\')):
		return errors.New(uiText("m_err_name_separator", nil, "Name must not contain path separators"))
	case strings.ContainsRune(name, 0):
		return errors.New(uiText("m_err_name_control", nil, "Names cannot contain control characters"))
	case !utf8.ValidString(name):
		return errors.New(uiText("m_err_name_encoding", nil, "Name is not valid text"))
	case len(name) > 255:
		return errors.New(uiText("m_err_name_long", nil, "Name is longer than 255 bytes"))
	}
	if !windows {
		return nil
	}
	for _, r := range name {
		if r < 0x20 {
			return errors.New(uiText("m_err_name_control", nil, "Names cannot contain control characters"))
		}
		if strings.ContainsRune(`<>:"|?*`, r) {
			return errors.New(uiText("m_err_name_char", map[string]any{"Char": string(r)}, "Windows names cannot contain "+string(r)))
		}
	}
	if strings.HasSuffix(name, " ") || strings.HasSuffix(name, ".") {
		return errors.New(uiText("m_err_name_trailing", nil, "Windows names cannot end with a space or a dot (Windows would drop it)"))
	}
	stem := name
	if i := strings.IndexByte(stem, '.'); i >= 0 {
		stem = stem[:i]
	}
	if windowsReserved[strings.ToUpper(strings.TrimRight(stem, " "))] {
		return errors.New(uiText("m_err_name_reserved", map[string]any{"Name": stem}, stem+" is a reserved device name on Windows"))
	}
	return nil
}

// validateRelPath checks each part of a relative path typed into Create ("a/b/file.txt").
func validateRelPath(rel string, windows bool) error {
	sep := "/"
	if windows {
		rel = strings.ReplaceAll(rel, `\`, "/")
	}
	if strings.HasPrefix(rel, sep) || (windows && len(rel) > 1 && rel[1] == ':') {
		return errors.New(uiText("m_err_name_absolute", nil, "Enter a name inside this folder, not a full path"))
	}
	for part := range strings.SplitSeq(rel, sep) {
		if part == ".." {
			return errors.New(uiText("m_err_name_parent", nil, "Names cannot point outside this folder (..)"))
		}
		if err := validateName(part, windows); err != nil {
			return err
		}
	}
	return nil
}

// localNamesAreWindows reports whether local names follow Windows rules.
func localNamesAreWindows() bool { return runtime.GOOS == "windows" }

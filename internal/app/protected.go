package app

import (
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
)

// Some folders must not be deleted, moved or renamed by a slip of the finger: operating
// system folders (and anything inside them), the home folder and the folders above it,
// and folders holding keys. Deleting them needs the folder's name typed out; moving and
// renaming them is refused.

// unixSystemDirs are protected together with everything inside them.
var unixSystemDirs = []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/libx32",
	"/opt", "/proc", "/root", "/run", "/sbin", "/srv", "/sys", "/usr", "/var",
	"/System", "/Library", "/Applications", "/private", "/cores"}

// unixMountDirs are protected themselves, but not their contents (other drives).
var unixMountDirs = []string{"/home", "/Users", "/Volumes", "/media", "/mnt", "/tmp"}

// localProtectedDirs returns (subtree, exact) protected folders for this machine.
func localProtectedDirs() (subtree, exact []string) {
	if runtime.GOOS == "windows" {
		for _, env := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData"} {
			if v := os.Getenv(env); v != "" {
				subtree = append(subtree, v)
			}
		}
		drive := os.Getenv("SystemDrive")
		if drive == "" {
			drive = "C:"
		}
		subtree = append(subtree, drive+`\$Recycle.Bin`, drive+`\System Volume Information`, drive+`\Recovery`, drive+`\Boot`)
	} else {
		subtree = append(subtree, unixSystemDirs...)
		exact = append(exact, unixMountDirs...)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		subtree = append(subtree, homeKeyDirs(home)...)
	}
	if dir, err := config.Dir(); err == nil {
		subtree = append(subtree, dir)
	}
	return subtree, exact
}

func homeKeyDirs(home string) []string {
	return []string{filepath.Join(home, ".ssh"), filepath.Join(home, ".gnupg")}
}

// protectedReason explains why p needs a typed confirmation before it is deleted (and
// may not be moved or renamed), or returns "".
func (m *model) protectedReason(p string) string {
	if strings.HasPrefix(p, "ssh://") {
		_, rp, ok := m.resolveSSHPanePath(p)
		if !ok {
			return ""
		}
		return remoteProtectedReason(rp)
	}
	if !filepath.IsAbs(p) {
		return ""
	}
	for _, d := range m.cfg.ProtectedPaths {
		if d = expandHomePath(strings.TrimSpace(d)); d == "" {
			continue
		}
		if ops.IsWithin(d, p) {
			return uiText("protect_user", map[string]any{"Path": d}, "protected in config: "+d)
		}
		if ops.IsWithin(p, d) && pathExists(d) {
			return uiText("protect_contains", map[string]any{"Path": d}, "it contains the protected "+d)
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if ops.SamePath(p, home) {
			return uiText("protect_home", nil, "your home folder")
		}
		if ops.IsWithin(p, home) {
			return uiText("protect_contains_home", nil, "it contains your home folder")
		}
		for _, d := range homeKeyDirs(home) {
			if ops.IsWithin(d, p) {
				return uiText("protect_system", map[string]any{"Path": d}, "system folder "+d)
			}
		}
	}
	// Temporary files are fair game even where the temp folder sits inside a system folder
	// (macOS keeps it under /private/var/folders).
	if tmp := os.TempDir(); tmp != "" && ops.IsWithin(tmp, p) && !ops.SamePath(tmp, p) {
		return ""
	}
	subtree, exact := localProtectedDirs()
	for _, d := range exact {
		if ops.SamePath(p, d) {
			return uiText("protect_system", map[string]any{"Path": d}, "system folder "+d)
		}
	}
	for _, d := range subtree {
		if ops.IsWithin(d, p) {
			return uiText("protect_system", map[string]any{"Path": d}, "system folder "+d)
		}
		// Deleting a folder deletes the protected one inside it too.
		if ops.IsWithin(p, d) && pathExists(d) {
			return uiText("protect_contains", map[string]any{"Path": d}, "it contains the protected "+d)
		}
	}
	return ""
}

// remoteProtectedReason applies the Unix rules to a path on an SSH host.
func remoteProtectedReason(rp string) string {
	rp = path.Clean(rp)
	if parent := path.Dir(rp); rp == "~" || strings.HasPrefix(rp, "~/.ssh") || strings.HasPrefix(rp, "~/.gnupg") ||
		rp != parent && (parent == "/home" || parent == "/Users") {
		return uiText("protect_remote_keys", nil, "home folder or keys on the server")
	}
	if rp == "/" {
		return uiText("protect_system", map[string]any{"Path": rp}, "system folder "+rp)
	}
	for _, d := range unixSystemDirs {
		if rp == d || strings.HasPrefix(rp, d+"/") {
			return uiText("protect_system", map[string]any{"Path": d}, "system folder "+d)
		}
	}
	for _, d := range unixMountDirs {
		if rp == d {
			return uiText("protect_system", map[string]any{"Path": d}, "system folder "+d)
		}
	}
	if strings.HasSuffix(rp, "/.ssh") || strings.Contains(rp, "/.ssh/") {
		return uiText("protect_remote_keys", nil, "home folder or keys on the server")
	}
	return ""
}

// protectedPaths returns the protected items among paths with their reasons.
func (m *model) protectedPaths(paths []string) (items, reasons []string) {
	for _, p := range paths {
		if r := m.protectedReason(p); r != "" {
			items = append(items, p)
			reasons = append(reasons, r)
		}
	}
	return items, reasons
}

// protectedWord is what the user must type to confirm: the item's name, or DELETE when
// several protected items are involved.
func protectedWord(items []string) string {
	if len(items) != 1 {
		return "DELETE"
	}
	p := items[0]
	if strings.HasPrefix(p, "ssh://") {
		if i := strings.LastIndex(p, "|"); i >= 0 {
			p = p[i+1:]
		}
		return path.Base(p)
	}
	return filepath.Base(p)
}

// askProtectedDelete opens the typed confirmation; next ("trash" or "delete") runs on a match.
func (m *model) askProtectedDelete(items, reasons []string, next string) {
	m.protectedNext = next
	m.protectedWord = protectedWord(items)
	lines := make([]string, 0, len(items)+2)
	for i, p := range items {
		if i == 6 {
			lines = append(lines, uiText("m_delete_more", map[string]any{"Count": len(items) - 6}, "..."))
			break
		}
		lines = append(lines, "  "+p+"  ("+reasons[i]+")")
	}
	title := uiText("m_title_protected", map[string]any{"Word": m.protectedWord},
		"Protected items. Type "+m.protectedWord+" to confirm") + "\n" + strings.Join(lines, "\n")
	m.openPrompt(prompt.KindProtected, title, "")
}

// submitProtected checks the typed word and continues the delete on a match.
func (m *model) submitProtected(input string) {
	want, next := m.protectedWord, m.protectedNext
	m.protectedWord, m.protectedNext = "", ""
	match := strings.TrimSpace(input) == want
	if !match && (runtime.GOOS == "windows" || runtime.GOOS == "darwin") {
		match = strings.EqualFold(strings.TrimSpace(input), want)
	}
	if !match {
		m.resetDelete()
		m.status = uiText("m_status_protected_mismatch", nil, "The name did not match; nothing was deleted")
		return
	}
	m.deleteProtectedOK = true
	if next == "trash" {
		m.confirmTrash()
		return
	}
	m.confirmDelete()
}

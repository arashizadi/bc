package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/arash/bc/internal/config"
	"github.com/arash/bc/internal/prompt"
	"github.com/arash/bc/internal/remote"
)

type connectionProbe struct {
	Name      string
	Addr      string
	Up        bool
	LatencyMS float64
	IPv4      string
	IPv6      string
	K8sAPIUp  bool
	Metrics   *remote.Metrics // set for hosts with a live SSH connection (RFC J6)
}

type discoveredConn struct {
	profile remote.Profile
	source  string
}

func (m *model) openConnectionsRoot() {
	m.connectionMode = "existing"
	type cwrap struct {
		idx  int
		name string
		last time.Time
		kind string
		prof remote.Profile
	}
	items := make([]cwrap, 0, len(m.cfg.Connections)+8)
	for i, c := range m.cfg.Connections {
		name := c.Name
		if name == "" {
			name = c.User + "@" + c.Host
		}
		items = append(items, cwrap{
			idx:  i,
			name: fmt.Sprintf("%s (%s | bc)", name, c.Type),
			last: m.connLastUsed[connectionKey(c)],
			kind: "saved",
			prof: c,
		})
	}
	for _, d := range discoverDefaultConnections() {
		c := d.profile
		name := c.Name
		if name == "" {
			name = c.User + "@" + c.Host
		}
		items = append(items, cwrap{
			idx:  -1,
			name: fmt.Sprintf("%s (%s | %s)", name, c.Type, d.source),
			last: m.connLastUsed[connectionKey(c)],
			kind: "discovered",
			prof: c,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		li := items[i].last
		lj := items[j].last
		if li.Equal(lj) {
			return strings.ToLower(items[i].name) < strings.ToLower(items[j].name)
		}
		if li.IsZero() {
			return false
		}
		if lj.IsZero() {
			return true
		}
		return li.After(lj)
	})

	opts := make([]string, 0, len(items)+5)
	m.connOptionIndex = make([]int, 0, len(items)+5)
	m.connOptionKind = make([]string, 0, len(items)+5)
	m.connOptionProf = make([]remote.Profile, 0, len(items)+5)
	for _, it := range items {
		suffix := ""
		if !it.last.IsZero() {
			suffix = " | last used: " + it.last.Format("2006-01-02 15:04")
		}
		opts = append(opts, it.name+suffix)
		m.connOptionIndex = append(m.connOptionIndex, it.idx)
		m.connOptionKind = append(m.connOptionKind, it.kind)
		m.connOptionProf = append(m.connOptionProf, it.prof)
	}
	opts = append(opts, "+ Add SSH", "+ Add SFTP", "+ Add Kube", "Close")
	m.connOptionIndex = append(m.connOptionIndex, -1, -1, -1, -1)
	m.connOptionKind = append(m.connOptionKind, "add_ssh", "add_sftp", "add_kube", "close")
	m.connOptionProf = append(m.connOptionProf, remote.Profile{}, remote.Profile{}, remote.Profile{}, remote.Profile{})
	m.openConfirm(prompt.KindConnections, "Connections", opts, 0)
}

func (m *model) beginAddSSHWizard() {
	m.connectionMode = "add_ssh_name"
	m.connDraftName = ""
	m.connDraftUser = ""
	m.connDraftHost = ""
	m.connDraftPort = 22
	m.connDraftKeyPath = ""
	m.openPrompt(prompt.KindConnections, uiText("m_title_add_ssh_name", nil, "Add SSH - Name"), "")
}

func (m *model) deleteConnectionSelection() bool {
	if m.connDeleteKind == "saved" && m.connDeleteIndex >= 0 && m.connDeleteIndex < len(m.cfg.Connections) {
		name := m.cfg.Connections[m.connDeleteIndex].Name
		if name == "" {
			name = m.cfg.Connections[m.connDeleteIndex].User + "@" + m.cfg.Connections[m.connDeleteIndex].Host
		}
		m.cfg.Connections = append(m.cfg.Connections[:m.connDeleteIndex], m.cfg.Connections[m.connDeleteIndex+1:]...)
		m.saveConfigKeys("connections")
		m.status = uiText("st_deleted_connection", map[string]any{"Value": name}, "Deleted connection: "+name)
		m.openConnectionsRoot()
		return true
	}
	if m.connDeleteKind == "discovered" {
		name := m.connDeleteProf.Name
		if name == "" {
			name = m.connDeleteProf.User + "@" + m.connDeleteProf.Host
		}
		if err := removeDiscoveredConnection(m.connDeleteProf); err != nil {
			m.status = uiText("m_status_delete_discovered_failed", map[string]any{"Error": err.Error()}, "Delete discovered failed: "+err.Error())
		} else {
			m.status = uiText("st_deleted_discovered_source_connection", map[string]any{"Value": name}, "Deleted discovered source connection: "+name)
		}
		m.openConnectionsRoot()
		return true
	}
	return false
}

func (m *model) connectionDeleteTargetKey() string {
	if m.connDeleteKind == "saved" && m.connDeleteIndex >= 0 && m.connDeleteIndex < len(m.cfg.Connections) {
		return connectionKey(m.cfg.Connections[m.connDeleteIndex])
	}
	if m.connDeleteKind == "discovered" {
		return connectionKey(m.connDeleteProf)
	}
	return ""
}

func (m *model) connectionDeleteTargetInUse() bool {
	key := m.connectionDeleteTargetKey()
	if key == "" {
		return false
	}
	return m.anyPaneOnConnection(key)
}

func (m *model) fallbackPathForDeletedConnection(p *pane, deletedKey string) string {
	for _, candidate := range slices.Backward(p.HistoryBack) {
		if candidate == "" || isSSHPathForConnection(candidate, deletedKey) {
			continue
		}
		return candidate
	}
	return myComputerPath
}

func (m *model) relocatePanesForDeletedConnection() {
	deletedKey := m.connectionDeleteTargetKey()
	if deletedKey == "" {
		return
	}
	for i := range m.panes {
		p := &m.panes[i]
		if isSSHPathForConnection(p.Path, deletedKey) {
			m.navigateTo(p, m.fallbackPathForDeletedConnection(p, deletedKey), true)
		}
	}
}

func (m *model) connectionProfileInUse(c remote.Profile) bool {
	if c.Type != "ssh" && c.Type != "sftp" {
		return false
	}
	key := connectionKey(c)
	return m.anyPaneOnConnection(key)
}

func connectionKey(c remote.Profile) string {
	return strings.ToLower(c.Type + "|" + c.User + "|" + c.Host + "|" + strconv.Itoa(c.Port) + "|" + c.Name + "|" + expandHomePath(c.KeyPath))
}

func discoverDefaultConnections() []discoveredConn {
	out := make([]discoveredConn, 0, 16)
	seen := map[string]struct{}{}
	for _, c := range discoverSSHProfiles() {
		k := connectionKey(c)
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, discoveredConn{profile: c, source: "ssh-config"})
	}
	for _, c := range discoverKubeProfiles() {
		k := connectionKey(c)
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, discoveredConn{profile: c, source: "kube-config"})
	}
	return out
}

func discoverSSHProfiles() []remote.Profile {
	hosts := remote.LoadSSHConfig()
	out := make([]remote.Profile, 0, len(hosts))
	for _, h := range hosts {
		p := remote.Profile{Name: h.Alias, Type: "ssh", Host: h.HostName, User: h.User, Port: h.Port, KeyPath: expandHomePath(h.IdentityFile)}
		if h.NeedsCLI {
			p.Backend = "cli"
		}
		out = append(out, p)
	}
	return out
}

func discoverKubeProfiles() []remote.Profile {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	path := filepath.Join(home, ".kube", "config")
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	lines := strings.Split(string(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))), "\n")
	out := make([]remote.Profile, 0, 16)
	inContexts := false
	for _, ln := range lines {
		raw := strings.TrimRight(ln, " \t")
		trim := strings.TrimSpace(raw)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		if strings.HasPrefix(trim, "contexts:") {
			inContexts = true
			continue
		}
		if inContexts && len(raw) > 0 && (raw[0] != ' ' && raw[0] != '\t') && !strings.HasPrefix(trim, "-") {
			inContexts = false
		}
		if !inContexts {
			continue
		}
		if strings.HasPrefix(trim, "- name:") || strings.HasPrefix(trim, "name:") {
			name := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(trim, "- name:"), "name:"))
			name = strings.Trim(name, `"'`)
			if name != "" {
				out = append(out, remote.Profile{Name: name, Type: "kube", Host: name, Port: 6443})
			}
		}
	}
	return out
}

func (m *model) importDiscoveredConnection(c remote.Profile) {
	for _, ex := range m.cfg.Connections {
		if strings.EqualFold(ex.Type, c.Type) &&
			strings.EqualFold(ex.Host, c.Host) &&
			strings.EqualFold(ex.User, c.User) &&
			ex.Port == c.Port {
			m.status = uiText("st_connection_already_managed", map[string]any{"Value": c.Name}, "Connection already managed: "+c.Name)
			return
		}
	}
	m.cfg.Connections = append(m.cfg.Connections, c)
	m.saveConfigKeys("connections")
	m.status = uiText("st_imported_connection", map[string]any{"Value": c.Name}, "Imported connection: "+c.Name)
}

func removeDiscoveredConnection(c remote.Profile) error {
	switch strings.ToLower(c.Type) {
	case "ssh", "sftp":
		return removeSSHConfigHost(c.Name)
	case "kube":
		return removeKubeContext(c.Name)
	default:
		return fmt.Errorf("unsupported discovered source type: %s", c.Type)
	}
}

func removeSSHConfigHost(alias string) error {
	if strings.TrimSpace(alias) == "" {
		return fmt.Errorf("missing ssh host alias")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := filepath.Join(home, ".ssh", "config")
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))), "\n")
	out := make([]string, 0, len(lines))
	skipping := false
	removed := false
	for _, ln := range lines {
		trim := strings.TrimSpace(ln)
		if strings.HasPrefix(strings.ToLower(trim), "host ") {
			fields := strings.Fields(trim)
			match := false
			for _, h := range fields[1:] {
				if strings.EqualFold(h, alias) {
					match = true
					break
				}
			}
			skipping = match
			if match {
				removed = true
				continue
			}
		}
		if skipping {
			low := strings.ToLower(strings.TrimSpace(ln))
			if strings.HasPrefix(low, "host ") {
				skipping = false
			} else {
				continue
			}
		}
		out = append(out, ln)
	}
	if !removed {
		return fmt.Errorf("host alias not found in ssh config: %s", alias)
	}
	return os.WriteFile(path, []byte(strings.Join(out, "\n")), 0o600)
}

func removeKubeContext(name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("missing kube context name")
	}
	kubectl, err := exec.LookPath("kubectl")
	if err != nil {
		return fmt.Errorf("kubectl not found in PATH")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, kubectl, "config", "delete-context", name)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

func expandHomePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "~"+string(os.PathSeparator)) || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func knownSSHPrivateKeys() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	dir := filepath.Join(home, ".ssh")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]string, 0, 8)
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		l := strings.ToLower(n)
		if strings.HasSuffix(l, ".pub") || strings.Contains(l, "known_hosts") || strings.Contains(l, "config") || strings.Contains(l, "authorized_keys") {
			continue
		}
		p := filepath.Join(dir, n)
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.Mode().IsRegular() {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

func (m *model) handleConnectionsTypeAhead(runes []rune) {
	if len(runes) == 0 || m.connectionMode != "existing" || !m.prompts.ConfirmMode {
		return
	}
	now := time.Now()
	if now.After(m.connJumpUntil) {
		m.connJumpBuffer = ""
	}
	m.connJumpBuffer += strings.ToLower(string(runes))
	m.connJumpUntil = now.Add(3 * time.Second)
	start := m.prompts.Selected + 1
	for range 2 {
		for i := start; i < len(m.prompts.Options); i++ {
			if strings.Contains(strings.ToLower(m.prompts.Options[i]), m.connJumpBuffer) {
				m.prompts.Selected = i
				m.status = uiText("st_connections_jump", map[string]any{"Value": m.connJumpBuffer}, "Connections jump: "+m.connJumpBuffer)
				return
			}
		}
		start = 0
	}
}

func connectionPromptSummary(cfg config.Config) string {
	if len(cfg.Connections) == 0 {
		return "No saved connections"
	}
	first := cfg.Connections[0]
	return uiText("m_connections_summary", map[string]any{"Count": len(cfg.Connections), "User": first.User, "Host": first.Host}, "Connections")
}

// anyPaneOnConnection reports whether some pane is browsing the connection with key.
func (m *model) anyPaneOnConnection(key string) bool {
	for _, p := range m.panes {
		if isSSHPathForConnection(p.Path, key) {
			return true
		}
	}
	return false
}

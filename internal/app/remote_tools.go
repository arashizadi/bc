package app

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/remote"
	"github.com/arashizadi/bc/internal/safeexec"
)

// Opening tool connections: My Computer lists "Docker containers", "Podman containers"
// and "rclone remotes" when the tool is installed; Enter lists what is running or
// configured and opens the one picked. In the Kubernetes explorer, Enter on a pod opens
// its files (Shift+Enter shows kubectl describe). Connections can also be saved in
// config.yaml ("connections:" with type docker, podman, kubepod or rclone).

// toolTarget is one container or remote that can be opened.
type toolTarget struct {
	Label   string
	Profile remote.Profile
}

// toolKinds are the tool connections My Computer offers, in order.
var toolKinds = []struct{ kind, tool, key, label string }{
	{connDocker, "docker", "tool_kind_docker", "Docker containers"},
	{connPodman, "podman", "tool_kind_podman", "Podman containers"},
	{connRclone, "rclone", "tool_kind_rclone", "rclone remotes (S3, GCS, Azure, Drive, ...)"},
}

// toolKindEntries are My Computer's entries for installed tools.
func toolKindEntries() []fs.Entry {
	var out []fs.Entry
	for _, k := range toolKinds {
		if _, err := lookTool(k.tool); err != nil {
			continue
		}
		label := uiText(k.key, nil, k.label)
		out = append(out, fs.Entry{Name: "[" + strings.ToUpper(k.kind) + "] " + label, Path: "remote://tools|" + k.kind, IsDir: true})
	}
	return out
}

// toolDiscover lists running containers or configured rclone remotes; tests replace it.
var toolDiscover = func(kind string) ([]toolTarget, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var out bytes.Buffer
	var targets []toolTarget
	switch kind {
	case connDocker, connPodman:
		if err := runTool(ctx, nil, &out, kind, "ps", "--format", "{{.Names}}\t{{.Image}}\t{{.Status}}"); err != nil {
			return nil, err
		}
		for l := range strings.Lines(out.String()) {
			name, rest, _ := strings.Cut(strings.TrimSpace(l), "\t")
			image, status, _ := strings.Cut(rest, "\t")
			if name == "" {
				continue
			}
			targets = append(targets, toolTarget{
				Label:   safeName(name) + "   " + safeName(image) + " · " + safeName(status),
				Profile: remote.Profile{Type: kind, Host: name},
			})
		}
	case connRclone:
		if err := runTool(ctx, nil, &out, "rclone", "listremotes", "--long"); err != nil {
			return nil, err
		}
		for l := range strings.Lines(out.String()) {
			name, typ, _ := strings.Cut(strings.TrimSpace(l), ":")
			if name == "" {
				continue
			}
			label := safeName(name)
			if typ = strings.TrimSpace(typ); typ != "" {
				label += "   (" + safeName(typ) + ")"
			}
			targets = append(targets, toolTarget{Label: label, Profile: remote.Profile{Type: connRclone, Host: name}})
		}
	default:
		return nil, errors.New("unknown connection kind " + kind)
	}
	return targets, nil
}

// toolDiscoveredMsg delivers the containers or remotes found.
type toolDiscoveredMsg struct {
	Kind    string
	Targets []toolTarget
	Err     error
}

// openToolPicker lists containers or remotes in the background.
func (m *model) openToolPicker(kind string) tea.Cmd {
	m.status = uiText("m_status_tool_discovering", map[string]any{"Kind": kind}, "Looking for "+kind+"...")
	return func() tea.Msg {
		targets, err := toolDiscover(kind)
		return toolDiscoveredMsg{Kind: kind, Targets: targets, Err: err}
	}
}

// applyToolDiscovery offers what was found.
func (m *model) applyToolDiscovery(msg toolDiscoveredMsg) {
	switch {
	case msg.Err != nil:
		m.status = uiText("m_status_tool_discovery_failed", map[string]any{"Kind": msg.Kind, "Error": msg.Err.Error()}, msg.Err.Error())
		return
	case len(msg.Targets) == 0:
		m.status = uiText("m_status_tool_none_found", map[string]any{"Kind": msg.Kind}, "Nothing found")
		return
	}
	items := make([]pickItem, len(msg.Targets))
	byValue := map[string]remote.Profile{}
	for i, t := range msg.Targets {
		v := connectionKey(t.Profile)
		items[i] = pickItem{Label: t.Label, Value: v}
		byValue[v] = t.Profile
	}
	m.openPick(uiText("m_title_tool_pick", map[string]any{"Kind": msg.Kind}, "Open"), items, func(m *model, it pickItem) tea.Cmd {
		if c, ok := byValue[it.Value]; ok {
			m.navigateToSSHProfile(c, true)
		}
		return nil
	})
}

// openPodFiles opens the files of the pod at a kube explorer path, asking which container
// when the pod has several.
func (m *model) openPodFiles(kubePath string) tea.Cmd {
	loc, ok := parseKubePath(kubePath)
	if !ok || loc.Pod == "" {
		return nil
	}
	containers := m.kubeItems[kubePath].Containers
	prof := func(container string) remote.Profile {
		return remote.Profile{Type: connPod, Host: loc.Pod, Namespace: loc.Namespace, Context: loc.Context, Container: container}
	}
	switch len(containers) {
	case 0:
		m.navigateToSSHProfile(prof(""), true) // kubectl picks the default container
	case 1:
		m.navigateToSSHProfile(prof(containers[0]), true)
	default:
		items := make([]pickItem, len(containers))
		for i, c := range containers {
			items[i] = pickItem{Label: safeName(c), Value: c}
		}
		m.openPick(uiText("m_title_pick_container", map[string]any{"Pod": loc.Pod}, "Container"), items, func(m *model, it pickItem) tea.Cmd {
			m.navigateToSSHProfile(prof(it.Value), true)
			return nil
		})
	}
	return nil
}

// toolEditorCmd runs the terminal editor inside a container or pod on rp.
func toolEditorCmd(c remote.Profile, rp string) (*exec.Cmd, error) {
	const script = `exec ${EDITOR:-vi} "$1"`
	switch strings.ToLower(c.Type) {
	case connDocker, connPodman:
		bin, err := lookTool(strings.ToLower(c.Type))
		if err != nil {
			return nil, err
		}
		args := []string{"exec", "-it"}
		if c.User != "" {
			args = append(args, "-u", c.User)
		}
		return safeexec.Command(bin, append(args, c.Host, "sh", "-c", script, "sh", rp)...), nil
	case connPod:
		bin, err := lookTool("kubectl")
		if err != nil {
			return nil, err
		}
		var args []string
		if c.Context != "" {
			args = append(args, "--context", c.Context)
		}
		args = append(args, "exec", "-it", "-n", c.Namespace, c.Host)
		if c.Container != "" {
			args = append(args, "-c", c.Container)
		}
		return safeexec.Command(bin, append(args, "--", "sh", "-c", script, "sh", rp)...), nil
	}
	return nil, errors.New(uiText("m_err_rclone_edit", nil, "Files on rclone remotes cannot be edited in place: copy the file to a local folder"))
}

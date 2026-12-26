package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/remote"
	"github.com/arashizadi/bc/internal/safeexec"
)

// Kubernetes (RFC J7). Selecting a kube context opens k9s when it is installed; bc is
// suspended while k9s runs and resumes exactly where it was. Without k9s (or with
// Shift+Enter) a lean built-in explorer browses the cluster in a pane:
//
//	kube://<context>                       namespaces
//	kube://<context>/<ns>                  deployments
//	kube://<context>/<ns>/<deploy>         pods of the deployment
//	kube://<context>/<ns>/<deploy>/<pod>   a pod; Enter opens its files (remote_tools.go),
//	                                       Shift+Enter shows `kubectl describe`
//
// Segments are URL path-escaped because context names often contain "/" or ":".
const kubeScheme = "kube://"

const kubeTimeout = 20 * time.Second

// kubeLoc is a parsed kube pane path.
type kubeLoc struct {
	Context, Namespace, Deployment, Pod string
}

func (l kubeLoc) depth() int {
	switch {
	case l.Pod != "":
		return 4
	case l.Deployment != "":
		return 3
	case l.Namespace != "":
		return 2
	}
	return 1
}

func (l kubeLoc) path() string {
	parts := []string{l.Context, l.Namespace, l.Deployment, l.Pod}[:l.depth()]
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return kubeScheme + strings.Join(parts, "/")
}

// parent is one level up; the context root's parent is My Computer.
func (l kubeLoc) parent() string {
	switch l.depth() {
	case 4:
		l.Pod = ""
	case 3:
		l.Deployment = ""
	case 2:
		l.Namespace = ""
	default:
		return myComputerPath
	}
	return l.path()
}

func parseKubePath(p string) (kubeLoc, bool) {
	raw, ok := strings.CutPrefix(p, kubeScheme)
	if !ok || raw == "" {
		return kubeLoc{}, false
	}
	segs := strings.Split(strings.Trim(raw, "/"), "/")
	if len(segs) > 4 {
		return kubeLoc{}, false
	}
	vals := make([]string, 4)
	for i, s := range segs {
		v, err := url.PathUnescape(s)
		if err != nil || v == "" {
			return kubeLoc{}, false
		}
		vals[i] = v
	}
	return kubeLoc{Context: vals[0], Namespace: vals[1], Deployment: vals[2], Pod: vals[3]}, true
}

func kubeDisplayPath(p string) string {
	l, ok := parseKubePath(p)
	if !ok {
		return p
	}
	parts := []string{"☸ " + l.Context, l.Namespace, l.Deployment, l.Pod}[:l.depth()]
	return strings.Join(parts, " › ")
}

func kubeCrumbs(p string) []crumb {
	l, ok := parseKubePath(p)
	if !ok {
		return []crumb{{label: p, path: p}}
	}
	out := []crumb{{label: "☸ " + l.Context, path: kubeLoc{Context: l.Context}.path()}}
	if l.Namespace != "" {
		out = append(out, crumb{label: l.Namespace, path: kubeLoc{Context: l.Context, Namespace: l.Namespace}.path()})
	}
	if l.Deployment != "" {
		out = append(out, crumb{label: l.Deployment, path: kubeLoc{Context: l.Context, Namespace: l.Namespace, Deployment: l.Deployment}.path()})
	}
	return out
}

// kubeItem is what the explorer knows about one listed object.
type kubeItem struct {
	Status     string      // short status shown next to the name (e.g. "2/3 ready")
	Warn       bool        // status needs attention (not ready, failing)
	Meta       [][2]string // details for the info pane and the metadata line
	Containers []string    // a pod's containers (Enter opens their files)
}

// kubeListedMsg delivers a listing for a kube pane.
type kubeListedMsg struct {
	PanePath string
	Entries  []fs.Entry
	Items    map[string]kubeItem
	Err      error
}

// kubeDescribedMsg delivers `kubectl describe pod` output for the preview.
type kubeDescribedMsg struct {
	Path string
	Text string
	Err  error
}

// k9sDoneMsg reports that k9s exited and bc has the terminal back.
type k9sDoneMsg struct {
	Context string
	Err     error
}

// openKubeContext opens a kube connection: k9s when available (unless builtin is forced),
// otherwise the built-in explorer in the active pane.
func (m *model) openKubeContext(c remote.Profile, builtin bool) tea.Cmd {
	ctxName := kubeContextName(c)
	if !builtin {
		if k9s, err := findK9s(); err == nil {
			m.status = uiText("kube_k9s_opening", map[string]any{"Context": ctxName}, "Opening k9s: "+ctxName)
			cmd := safeexec.Command(k9s, "--context", ctxName)
			return tea.ExecProcess(cmd, func(err error) tea.Msg { return k9sDoneMsg{Context: ctxName, Err: err} })
		}
	}
	m.navigateTo(m.active(), kubeLoc{Context: ctxName}.path(), true)
	m.status = uiText("kube_explorer_opened", map[string]any{"Context": ctxName}, "Kubernetes: "+ctxName)
	return nil
}

func kubeContextName(c remote.Profile) string {
	if c.Name != "" {
		return c.Name
	}
	return c.Host
}

func (m *model) handleK9sDone(msg k9sDoneMsg) {
	if msg.Err != nil {
		m.status = uiText("kube_k9s_failed", map[string]any{"Error": msg.Err.Error()}, "k9s exited: "+msg.Err.Error())
	} else {
		m.status = uiText("kube_k9s_returned", map[string]any{"Context": msg.Context}, "Back from k9s")
	}
	// The screen and panes are exactly as they were; refresh in case files changed meanwhile.
	m.refreshAll()
}

// loadKubePane starts a background listing for a kube pane.
func (m *model) loadKubePane(p *pane) {
	loc, ok := parseKubePath(p.Path)
	if !ok || loc.Pod != "" {
		p.Error = uiText("kube_invalid_path", nil, "invalid kubernetes path")
		p.Entries = nil
		p.Cursor = 0
		return
	}
	p.Loading = true
	p.Error = ""
	m.pendingCmds = append(m.pendingCmds, kubeListCmd(p.Path, loc))
}

func kubeListCmd(panePath string, loc kubeLoc) tea.Cmd {
	return func() tea.Msg {
		entries, items, err := kubeList(loc)
		return kubeListedMsg{PanePath: panePath, Entries: entries, Items: items, Err: err}
	}
}

// findK9s and kubectl are variables so tests can stand in for the real tools.
var (
	findK9s = func() (string, error) { return lookTool("k9s") }
	kubectl = runKubectl
)

// runKubectl runs kubectl against loc's context and returns stdout.
func runKubectl(loc kubeLoc, args ...string) ([]byte, error) {
	bin, err := lookTool("kubectl")
	if err != nil {
		return nil, errors.New(uiText("kube_no_kubectl", nil, "kubectl not found (install it or set tools.kubectl)"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), kubeTimeout)
	defer cancel()
	full := append([]string{"--context", loc.Context, "--request-timeout", "15s"}, args...)
	cmd := safeexec.CommandContext(ctx, bin, full...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(lastLine(msg))
		}
		return nil, err
	}
	return out, nil
}

// lastLine is kubectl's summary: it logs details first and ends with the actual error.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// Minimal views of the Kubernetes objects the explorer reads.
type kubeMeta struct {
	Name              string            `json:"name"`
	Namespace         string            `json:"namespace"`
	CreationTimestamp time.Time         `json:"creationTimestamp"`
	Labels            map[string]string `json:"labels"`
}

type kubeNamespaceList struct {
	Items []struct {
		Metadata kubeMeta `json:"metadata"`
		Status   struct {
			Phase string `json:"phase"`
		} `json:"status"`
	} `json:"items"`
}

type kubeDeploymentList struct {
	Items []struct {
		Metadata kubeMeta `json:"metadata"`
		Spec     struct {
			Replicas *int              `json:"replicas"`
			Selector kubeLabelSelector `json:"selector"`
			Template struct {
				Spec struct {
					Containers []struct {
						Name  string `json:"name"`
						Image string `json:"image"`
					} `json:"containers"`
				} `json:"spec"`
			} `json:"template"`
		} `json:"spec"`
		Status struct {
			ReadyReplicas     int `json:"readyReplicas"`
			UpdatedReplicas   int `json:"updatedReplicas"`
			AvailableReplicas int `json:"availableReplicas"`
		} `json:"status"`
	} `json:"items"`
}

type kubePodList struct {
	Items []struct {
		Metadata kubeMeta `json:"metadata"`
		Spec     struct {
			NodeName string `json:"nodeName"`
		} `json:"spec"`
		Status struct {
			Phase             string    `json:"phase"`
			PodIP             string    `json:"podIP"`
			StartTime         time.Time `json:"startTime"`
			ContainerStatuses []struct {
				Name         string `json:"name"`
				Ready        bool   `json:"ready"`
				RestartCount int    `json:"restartCount"`
				State        struct {
					Waiting *struct {
						Reason string `json:"reason"`
					} `json:"waiting"`
					Terminated *struct {
						Reason string `json:"reason"`
					} `json:"terminated"`
				} `json:"state"`
			} `json:"containerStatuses"`
		} `json:"status"`
	} `json:"items"`
}

// kubeJSON decodes kubectl output, ignoring the many fields the explorer does not read.
func kubeJSON(b []byte, v any) error {
	return json.Unmarshal(b, v)
}

func kubeList(loc kubeLoc) ([]fs.Entry, map[string]kubeItem, error) {
	items := map[string]kubeItem{}
	var entries []fs.Entry
	switch loc.depth() {
	case 1:
		out, err := kubectl(loc, "get", "namespaces", "-o", "json")
		if err != nil {
			return nil, nil, err
		}
		var list kubeNamespaceList
		if err := kubeJSON(out, &list); err != nil {
			return nil, nil, fmt.Errorf("namespaces: %w", err)
		}
		for _, ns := range list.Items {
			p := kubeLoc{Context: loc.Context, Namespace: ns.Metadata.Name}.path()
			entries = append(entries, fs.Entry{Name: ns.Metadata.Name, Path: p, IsDir: true, ModTime: ns.Metadata.CreationTimestamp})
			items[p] = kubeItem{
				Status: strings.ToLower(ns.Status.Phase),
				Warn:   ns.Status.Phase != "" && ns.Status.Phase != "Active",
				Meta: [][2]string{
					{"Kind", "Namespace"},
					{"Status", ns.Status.Phase},
					{"Age", kubeAge(ns.Metadata.CreationTimestamp)},
				},
			}
		}
	case 2:
		out, err := kubectl(loc, "get", "deployments", "-n", loc.Namespace, "-o", "json")
		if err != nil {
			return nil, nil, err
		}
		var list kubeDeploymentList
		if err := kubeJSON(out, &list); err != nil {
			return nil, nil, fmt.Errorf("deployments: %w", err)
		}
		for _, d := range list.Items {
			want := 1
			if d.Spec.Replicas != nil {
				want = *d.Spec.Replicas
			}
			p := kubeLoc{Context: loc.Context, Namespace: loc.Namespace, Deployment: d.Metadata.Name}.path()
			entries = append(entries, fs.Entry{Name: d.Metadata.Name, Path: p, IsDir: true, ModTime: d.Metadata.CreationTimestamp})
			meta := [][2]string{
				{"Kind", "Deployment"},
				{"Ready", fmt.Sprintf("%d/%d", d.Status.ReadyReplicas, want)},
				{"Up-to-date", strconv.Itoa(d.Status.UpdatedReplicas)},
				{"Available", strconv.Itoa(d.Status.AvailableReplicas)},
				{"Age", kubeAge(d.Metadata.CreationTimestamp)},
				{"Selector", d.Spec.Selector.String()},
			}
			for _, c := range d.Spec.Template.Spec.Containers {
				meta = append(meta, [2]string{"Image", c.Name + ": " + c.Image})
			}
			items[p] = kubeItem{Status: fmt.Sprintf("%d/%d ready", d.Status.ReadyReplicas, want), Warn: d.Status.ReadyReplicas < want, Meta: meta}
		}
	case 3:
		sel, err := kubeDeploymentSelector(loc)
		if err != nil {
			return nil, nil, err
		}
		out, err := kubectl(loc, "get", "pods", "-n", loc.Namespace, "-l", sel, "-o", "json")
		if err != nil {
			return nil, nil, err
		}
		var list kubePodList
		if err := kubeJSON(out, &list); err != nil {
			return nil, nil, fmt.Errorf("pods: %w", err)
		}
		for _, pod := range list.Items {
			l := loc
			l.Pod = pod.Metadata.Name
			p := l.path()
			ready, restarts := 0, 0
			reason := pod.Status.Phase
			for _, cs := range pod.Status.ContainerStatuses {
				if cs.Ready {
					ready++
				}
				restarts += cs.RestartCount
				switch {
				case cs.State.Waiting != nil && cs.State.Waiting.Reason != "":
					reason = cs.State.Waiting.Reason
				case cs.State.Terminated != nil && cs.State.Terminated.Reason != "":
					reason = cs.State.Terminated.Reason
				}
			}
			total := len(pod.Status.ContainerStatuses)
			entries = append(entries, fs.Entry{Name: pod.Metadata.Name, Path: p, ModTime: pod.Status.StartTime})
			var containers []string
			for _, cs := range pod.Status.ContainerStatuses {
				containers = append(containers, cs.Name)
			}
			items[p] = kubeItem{
				Containers: containers,
				Status:     fmt.Sprintf("%d/%d %s", ready, total, reason),
				Warn:       ready < total || (reason != "Running" && reason != "Succeeded"),
				Meta: [][2]string{
					{"Kind", "Pod"},
					{"Status", reason},
					{"Ready", fmt.Sprintf("%d/%d", ready, total)},
					{"Restarts", strconv.Itoa(restarts)},
					{"Node", pod.Spec.NodeName},
					{"IP", pod.Status.PodIP},
					{"Age", kubeAge(pod.Status.StartTime)},
				},
			}
		}
	}
	slices.SortFunc(entries, func(a, b fs.Entry) int { return strings.Compare(a.Name, b.Name) })
	return entries, items, nil
}

// kubeDeploymentSelector returns the label selector that finds a deployment's pods.
func kubeDeploymentSelector(loc kubeLoc) (string, error) {
	out, err := kubectl(loc, "get", "deployment", loc.Deployment, "-n", loc.Namespace, "-o", "json")
	if err != nil {
		return "", err
	}
	var d struct {
		Spec struct {
			Selector kubeLabelSelector `json:"selector"`
		} `json:"spec"`
	}
	if err := kubeJSON(out, &d); err != nil {
		return "", fmt.Errorf("deployment: %w", err)
	}
	sel := d.Spec.Selector.String()
	if sel == "" {
		return "", errors.New(uiText("kube_no_selector", nil, "deployment has no pod selector"))
	}
	return sel, nil
}

// kubeLabelSelector is how a deployment says which pods are its own. Every part must hold.
type kubeLabelSelector struct {
	MatchLabels      map[string]string `json:"matchLabels"`
	MatchExpressions []struct {
		Key      string   `json:"key"`
		Operator string   `json:"operator"`
		Values   []string `json:"values"`
	} `json:"matchExpressions"`
}

// String writes the selector the way kubectl's -l takes it.
func (s kubeLabelSelector) String() string {
	parts := make([]string, 0, len(s.MatchLabels)+len(s.MatchExpressions))
	for _, k := range slices.Sorted(maps.Keys(s.MatchLabels)) {
		parts = append(parts, k+"="+s.MatchLabels[k])
	}
	for _, e := range s.MatchExpressions {
		switch e.Operator {
		case "Exists":
			parts = append(parts, e.Key)
		case "DoesNotExist":
			parts = append(parts, "!"+e.Key)
		default: // In and NotIn; kubectl refuses an operator it does not know
			parts = append(parts, e.Key+" "+strings.ToLower(e.Operator)+" ("+strings.Join(e.Values, ",")+")")
		}
	}
	return strings.Join(parts, ",")
}

func kubeAge(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h"
	}
	return strconv.Itoa(int(d.Hours()/24)) + "d"
}

// applyKubeListing fills panes waiting for msg's listing.
func (m *model) applyKubeListing(msg kubeListedMsg) {
	if m.kubeItems == nil {
		m.kubeItems = map[string]kubeItem{}
	}
	maps.Copy(m.kubeItems, msg.Items)
	loc, _ := parseKubePath(msg.PanePath)
	for i := range m.panes {
		p := &m.panes[i]
		if p.Path != msg.PanePath {
			continue
		}
		p.Loading = false
		if msg.Err != nil {
			p.Error = msg.Err.Error()
			p.Entries = nil
			p.Cursor = 0
			continue
		}
		p.Error = ""
		keep := ""
		if p.Cursor >= 0 && p.Cursor < len(p.Entries) {
			keep = p.Entries[p.Cursor].Name
		}
		entries := []fs.Entry{{Name: "..", Path: loc.parent(), IsDir: true}}
		for _, e := range msg.Entries {
			if m.passesFilters(p, e.Name, e.IsDir) {
				entries = append(entries, e)
			}
		}
		p.Entries = entries
		p.Cursor = min(p.Cursor, len(entries)-1)
		for j, e := range entries {
			if e.Name == keep {
				p.Cursor = j
				break
			}
		}
		selectPending(p)
	}
	m.infoCache = infoView{} // details for the item under the cursor may have changed
}

// describeKubePod shows `kubectl describe pod` in the preview window.
func (m *model) describeKubePod(p string) tea.Cmd {
	loc, ok := parseKubePath(p)
	if !ok || loc.Pod == "" {
		return nil
	}
	m.openPreviewText(p, kubeDisplayPath(p), []string{uiText("kube_describing", nil, "Loading kubectl describe…")}, nil)
	return func() tea.Msg {
		out, err := kubectl(loc, "describe", "pod", loc.Pod, "-n", loc.Namespace)
		return kubeDescribedMsg{Path: p, Text: string(out), Err: err}
	}
}

func (m *model) applyKubeDescribe(msg kubeDescribedMsg) {
	if m.previewPath != msg.Path {
		return
	}
	if msg.Err != nil {
		m.previewLines = []string{msg.Err.Error()}
		return
	}
	lines := make([]string, 0, 64)
	for l := range strings.Lines(msg.Text) {
		lines = append(lines, sanitizeLine(strings.ReplaceAll(strings.TrimRight(l, "\r\n"), "\t", "    ")))
	}
	m.previewLines = lines
	m.previewScroll = 0
}

// kubeInfoView describes a kube entry for the info pane.
func (m model) kubeInfoView(e fs.Entry) infoView {
	v := infoView{Path: e.Path, Title: e.Name}
	it, ok := m.kubeItems[e.Path]
	if !ok {
		v.Note = kubeDisplayPath(e.Path)
		return v
	}
	v.Meta = it.Meta
	if loc, ok := parseKubePath(e.Path); ok && loc.Pod != "" {
		v.Note = uiText("kube_pod_hint", nil, "Enter opens its files, Shift+Enter shows kubectl describe")
	}
	return v
}

// kubeEntryMeta is the pane's metadata line for a kube entry.
func (m model) kubeEntryMeta(e fs.Entry) string {
	it, ok := m.kubeItems[e.Path]
	if !ok {
		return kubeDisplayPath(e.Path)
	}
	parts := make([]string, 0, len(it.Meta))
	for _, kv := range it.Meta {
		if kv[0] == "Kind" || kv[0] == "Image" || kv[0] == "Selector" || kv[1] == "" {
			continue
		}
		parts = append(parts, strings.ToLower(kv[0])+":"+kv[1])
	}
	return strings.Join(parts, " | ")
}

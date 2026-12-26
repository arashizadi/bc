package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/arashizadi/bc/internal/aichat"
	"github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/charmbracelet/x/ansi"
)

// AI context and plans. The model sees only files the user attached explicitly (Alt+A on
// selected items: a file's text, or a folder's listing). To change files it proposes a
// plan, which opens here as a dry run: every operation is checked against the disk, the
// order of the plan and the protected folders, problems are shown and those operations
// switched off. Enter applies the checked operations as one background job (conflicts are
// asked, deletes go to the trash); Esc rejects the plan. The model learns the outcome
// with the next message.

// Attachments.

type aiAttachment struct {
	path  string
	isDir bool
}

const (
	aiAttachMaxFile  = 256 << 10
	aiAttachMaxTotal = 1 << 20
	aiAttachMaxList  = 500
)

// attachToAI adds the selected (or cursor) local items to the next AI message.
func (m *model) attachToAI() {
	added := 0
	for _, p := range m.operablePaths() {
		if !filepath.IsAbs(p) || isArcPath(p) {
			continue
		}
		fi, err := os.Stat(p)
		if err != nil || !fi.IsDir() && !fi.Mode().IsRegular() {
			continue // reading a pipe or a device may never end
		}
		dup := false
		for _, a := range m.aiAttach {
			dup = dup || a.path == p
		}
		if !dup {
			m.aiAttach = append(m.aiAttach, aiAttachment{path: p, isDir: fi.IsDir()})
			added++
		}
	}
	if added == 0 {
		m.status = uiText("m_status_ai_attach_none", nil, "Select local files or folders to attach to the AI chat")
		return
	}
	m.status = uiText("m_status_ai_attached", map[string]any{"Count": len(m.aiAttach)}, "Attached for the AI chat (Ctrl+K)")
}

// aiAttachName is how the model sees an attached path: relative to the active folder when
// inside it, else its name alone (full paths only while folder sharing is on).
func (m model) aiAttachName(p string) string {
	if m.aiShareFolder {
		return p
	}
	if rel, err := filepath.Rel(m.active().Path, p); err == nil && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
		return filepath.ToSlash(rel)
	}
	return filepath.Base(p)
}

// buildAttachments reads the attached items for sending. Binary files are skipped; large
// files and folders are cut short (and say so).
func (m model) buildAttachments() (out []aichat.Attachment, notes []string) {
	total := 0
	for _, a := range m.aiAttach {
		name := m.aiAttachName(a.path)
		if a.isDir {
			entries, err := fs.ReadDir(a.path, m.cfg.ShowHidden, fs.SortName, true)
			if err != nil {
				notes = append(notes, name+": "+err.Error())
				continue
			}
			var b strings.Builder
			for i, e := range entries {
				if i == aiAttachMaxList {
					fmt.Fprintf(&b, "… and %d more\n", len(entries)-i)
					break
				}
				if e.IsDir {
					b.WriteString(e.Name + "/\n")
				} else {
					fmt.Fprintf(&b, "%s  (%s)\n", e.Name, humanSize(e.Size))
				}
			}
			if total+b.Len() > aiAttachMaxTotal {
				notes = append(notes, uiText("m_ai_note_too_much", map[string]any{"Name": name}, name+": over the 1 MB limit, not sent"))
				continue
			}
			out = append(out, aichat.Attachment{Name: name, Kind: "folder", Content: b.String()})
			total += b.Len()
			continue
		}
		data, err := readFileHead(a.path, aiAttachMaxFile+1)
		cut := false // by the file's size: a conversion changes the length of data
		if fi, statErr := os.Stat(a.path); statErr == nil {
			cut = fi.Size() > aiAttachMaxFile
		}
		data, isText := asText(data)
		switch {
		case err != nil:
			notes = append(notes, name+": "+err.Error())
			continue
		case !isText:
			notes = append(notes, uiText("m_ai_note_binary", map[string]any{"Name": name}, name+": binary, not sent"))
			continue
		case total+len(data) > aiAttachMaxTotal:
			notes = append(notes, uiText("m_ai_note_too_much", map[string]any{"Name": name}, name+": over the 1 MB limit, not sent"))
			continue
		}
		content := string(data)
		if cut {
			content = string(trimPartialRune(data[:min(len(data), aiAttachMaxFile)])) + "\n… (cut after 256 KB)"
		}
		out = append(out, aichat.Attachment{Name: name, Kind: "file", Content: content})
		total += len(content)
	}
	return out, notes
}

// Plan review.

// planItem is one operation of a plan, resolved against the disk.
type planItem struct {
	op       aichat.PlanOp
	from, to string // absolute paths; to is the destination folder for move/copy
	on       bool   // will run
	problem  string // why it cannot run
	note     string // something to know (e.g. a conflict that will be asked)
}

// resolvePlan checks each operation in plan order: what earlier operations create or
// remove counts, so "mkdir docs" followed by "move a.md docs" is fine.
func (m *model) resolvePlan(plan *aichat.Plan, base string) []planItem {
	created, removed := map[string]bool{}, map[string]bool{}
	key := func(p string) string {
		if p = filepath.Clean(p); ops.CaseInsensitiveFS() {
			p = strings.ToLower(p)
		}
		return p
	}
	exists := func(p string) (bool, bool) { // exists, isDir
		k := key(p)
		if removed[k] {
			return false, false
		}
		if created[k] {
			return true, true
		}
		fi, err := os.Lstat(p)
		return err == nil, err == nil && fi.IsDir()
	}
	abs := func(p string) string {
		p = filepath.FromSlash(strings.TrimSpace(p))
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(base, p)
	}
	items := make([]planItem, len(plan.Operations))
	for i, op := range plan.Operations {
		it := planItem{op: op, on: true}
		if op.From != "" {
			it.from = abs(op.From)
		}
		switch op.Op {
		case "rename":
			if !strings.ContainsAny(op.To, `/\`) {
				it.to = filepath.Join(filepath.Dir(it.from), op.To)
			} else {
				it.to = abs(op.To)
			}
		case "trash":
		default:
			it.to = abs(op.To)
		}
		switch {
		case !filepath.IsAbs(base):
			it.problem = uiText("plan_problem_local_only", nil, "plans apply to local folders only")
		case it.from != "" && func() bool { ok, _ := exists(it.from); return !ok }():
			it.problem = uiText("plan_problem_missing", nil, "does not exist")
		case it.from != "" && m.protectedReason(it.from) != "":
			it.problem = uiText("plan_problem_protected", map[string]any{"Reason": m.protectedReason(it.from)}, "protected")
		case it.to != "" && m.protectedReason(it.to) != "":
			it.problem = uiText("plan_problem_protected", map[string]any{"Reason": m.protectedReason(it.to)}, "protected")
		}
		if it.problem == "" {
			switch op.Op {
			case "rename":
				if err := validateName(filepath.Base(it.to), localNamesAreWindows()); err != nil {
					it.problem = err.Error()
				} else if ok, _ := exists(it.to); ok && key(it.to) != key(it.from) {
					it.problem = uiText("plan_problem_exists", nil, "the new name is taken")
				} else if key(filepath.Dir(it.to)) != key(filepath.Dir(it.from)) {
					it.note = uiText("plan_note_moves", nil, "also moves it to another folder")
				}
			case "move", "copy":
				if ok, isDir := exists(it.to); !ok || !isDir {
					it.problem = uiText("plan_problem_no_folder", nil, "the destination folder does not exist")
				} else if ops.IsWithin(it.from, it.to) {
					it.problem = uiText("plan_problem_into_itself", nil, "cannot go into itself")
				} else if ok, _ := exists(filepath.Join(it.to, filepath.Base(it.from))); ok {
					it.note = uiText("plan_note_conflict", nil, "an item with this name exists there: you will be asked")
				}
			case "mkdir":
				if ok, isDir := exists(it.to); ok && isDir {
					it.note = uiText("plan_note_exists", nil, "exists already")
				} else if ok {
					it.problem = uiText("plan_problem_file_there", nil, "a file has that name")
				}
			case "trash":
				it.note = uiText("plan_note_trash", nil, "goes to the Recycle Bin/Trash")
			}
		}
		if it.problem != "" {
			it.on = false
		} else {
			switch op.Op {
			case "rename", "move":
				removed[key(it.from)] = true
				dst := it.to
				if op.Op == "move" {
					dst = filepath.Join(it.to, filepath.Base(it.from))
				}
				created[key(dst)], removed[key(dst)] = true, false
			case "copy":
				dst := filepath.Join(it.to, filepath.Base(it.from))
				created[key(dst)], removed[key(dst)] = true, false
			case "mkdir":
				created[key(it.to)], removed[key(it.to)] = true, false
			case "trash":
				removed[key(it.from)] = true
			}
		}
		items[i] = it
	}
	return items
}

// openPlanReview shows a proposed plan as a dry run.
func (m *model) openPlanReview(plan *aichat.Plan) {
	m.aiPlan = plan
	m.aiPlanItems = m.resolvePlan(plan, m.aiBase)
	m.aiPlanSel = 0
	m.openPrompt(prompt.KindAIPlan, uiText("plan_title", nil, "Review the AI's plan"), "")
}

// handlePlanKey: Space toggles, Enter applies, Esc rejects.
func (m *model) handlePlanKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	n := len(m.aiPlanItems)
	switch msg.String() {
	case "up", "k":
		m.aiPlanSel = max(0, m.aiPlanSel-1)
	case "down", "j":
		m.aiPlanSel = min(max(0, n-1), m.aiPlanSel+1)
	case "space":
		if m.aiPlanSel < n && m.aiPlanItems[m.aiPlanSel].problem == "" {
			m.aiPlanItems[m.aiPlanSel].on = !m.aiPlanItems[m.aiPlanSel].on
		}
	case "enter":
		m.applyPlan()
	case "esc":
		m.rejectPlan()
	default:
		return nil, false
	}
	return nil, true
}

// planToken marks the tasks of an applied plan so its job can be recognized.
const planTaskPrefix = "aiplan-"

// applyPlan runs the checked operations as one background job, in plan order.
func (m *model) applyPlan() {
	plan := m.aiPlan
	if plan == nil {
		return
	}
	var tasks []ops.Task
	skipped := 0
	stamp := time.Now().UnixNano()
	for i, it := range m.aiPlanItems {
		if !it.on {
			skipped++
			continue
		}
		t := ops.Task{ID: fmt.Sprintf("%s%s-%d-%d", planTaskPrefix, plan.ID, stamp, i), ConflictPolicy: ops.ConflictAsk}
		switch it.op.Op {
		case "rename":
			t.Type, t.Sources, t.Target = ops.TaskRename, []string{it.from}, it.to
		case "move":
			t.Type, t.Sources, t.Target = ops.TaskMove, []string{it.from}, it.to
		case "copy":
			t.Type, t.Sources, t.Target = ops.TaskCopy, []string{it.from}, it.to
		case "mkdir":
			t.Type, t.Target = ops.TaskMkdir, it.to
		case "trash":
			t.Type, t.Sources = ops.TaskTrash, []string{it.from}
		}
		tasks = append(tasks, t)
	}
	m.prompts.Close()
	m.aiPlan, m.aiPlanItems = nil, nil
	if len(tasks) == 0 {
		m.planOutcome(plan.ID, "The user applied none of the proposed operations; nothing was changed.")
		m.aiLog = append(m.aiLog, aiLine{text: uiText("m_ai_plan_nothing", nil, "▸ Nothing to apply.")})
		m.openAIChat()
		return
	}
	m.aiPlanRun = planRun{id: plan.ID, total: len(tasks), skipped: skipped}
	m.planOutcome(plan.ID, fmt.Sprintf("The user applied %d of %d proposed operations; they are running.", len(tasks), len(tasks)+skipped))
	m.startJob("ai-plan", tasks)
	m.aiLog = append(m.aiLog, aiLine{text: uiText("m_ai_plan_applied", map[string]any{"Count": len(tasks), "Skipped": skipped}, "▸ Plan applied")})
	m.status = uiText("m_status_ai_plan_applied", map[string]any{"Count": len(tasks)}, "Applying the plan")
}

// rejectPlan drops the plan; the model is told nothing changed.
func (m *model) rejectPlan() {
	if m.aiPlan != nil {
		m.planOutcome(m.aiPlan.ID, "The user rejected the plan; nothing was changed.")
	}
	m.aiPlan, m.aiPlanItems = nil, nil
	m.prompts.Close()
	m.aiLog = append(m.aiLog, aiLine{text: uiText("m_ai_plan_rejected", nil, "▸ Plan rejected.")})
	m.openAIChat()
}

func (m *model) planOutcome(id, text string) {
	if m.ai != nil && id != "" {
		m.ai.PlanOutcome(id, text)
	}
}

// planRun remembers an applied plan until its job finishes.
type planRun struct {
	id             string
	total, skipped int
}

// planJobDone reports a finished plan job to the model (with the next message).
func (m *model) planJobDone(job *opJob, msg opDoneMsg) {
	if m.aiPlanRun.id == "" || len(job.tasks) == 0 || !strings.HasPrefix(job.tasks[0].ID, planTaskPrefix+m.aiPlanRun.id+"-") {
		return
	}
	r := m.aiPlanRun
	m.aiPlanRun = planRun{}
	text := fmt.Sprintf("The user applied %d of %d proposed operations. %d completed", r.total, r.total+r.skipped, len(msg.Completed))
	switch {
	case msg.Err != nil && msg.Err == ops.ErrCanceled:
		text += "; the user canceled the rest."
	case msg.Err != nil:
		text += "; then one failed: " + msg.Err.Error() + ". The operations after it did not run."
	default:
		text += "."
	}
	m.planOutcome(r.id, text)
}

// renderPlanReview draws the dry run.
func (m model) renderPlanReview() string {
	w := m.modalWidth(60, 8, 120)
	bodyW := w - 6
	lines := strings.Split(modalTitle(m.prompts.Title, bodyW), "\n")
	if m.aiPlan != nil {
		lines = append(lines, strings.Split(ansi.Wordwrap(safeLine(m.aiPlan.Summary), bodyW, ""), "\n")...)
	}
	lines = append(lines, "")
	ok, warn := lipgloss.NewStyle().Foreground(colSuccess), lipgloss.NewStyle().Foreground(colWarning)
	bad := lipgloss.NewStyle().Foreground(colError)
	hint := splitLines(hintBar(uiText("hint_plan", nil, "Space: on/off  Enter: apply  Esc: reject"), bodyW))
	rows := m.dialogRoom(len(lines)+2+len(hint), 40)
	start := max(0, min(m.aiPlanSel-rows/2, len(m.aiPlanItems)-rows))
	for i := start; i < len(m.aiPlanItems) && i < start+rows; i++ {
		it := m.aiPlanItems[i]
		box := "[ ]"
		if it.on {
			box = "[" + ok.Render("✓") + "]"
		}
		desc := planDescription(it, m.aiBase)
		line := box + " " + desc
		switch {
		case it.problem != "":
			line = "[-] " + desc + "  " + bad.Render("✗ "+safeLine(it.problem))
		case it.note != "":
			line += "  " + warn.Render("• "+safeLine(it.note))
		}
		if i == m.aiPlanSel {
			line = "▸ " + line
		} else {
			line = "  " + line
		}
		lines = append(lines, ansi.Truncate(line, bodyW, "…"))
	}
	on, total := 0, len(m.aiPlanItems)
	for _, it := range m.aiPlanItems {
		if it.on {
			on++
		}
	}
	lines = append(lines, "", mutedText(uiText("plan_counts", map[string]any{"On": on, "Total": total}, fmt.Sprintf("%d of %d will run", on, total))))
	return m.dialogFrame(w).Render(strings.Join(append(lines, hint...), "\n"))
}

// planDescription is one operation in words; paths inside the folder the plan was made
// for are shown relative to it.
func planDescription(it planItem, base string) string {
	name := func(p string) string {
		if rel, err := filepath.Rel(base, p); err == nil && rel != "." && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
			return safeName(rel)
		}
		return safeName(displayPath(p))
	}
	switch it.op.Op {
	case "rename":
		return uiText("plan_op_rename", map[string]any{"From": name(it.from), "To": safeName(filepath.Base(it.to))}, "rename "+it.from+" → "+it.to)
	case "move":
		return uiText("plan_op_move", map[string]any{"From": name(it.from), "To": name(it.to)}, "move "+it.from+" → "+it.to)
	case "copy":
		return uiText("plan_op_copy", map[string]any{"From": name(it.from), "To": name(it.to)}, "copy "+it.from+" → "+it.to)
	case "mkdir":
		return uiText("plan_op_mkdir", map[string]any{"To": name(it.to)}, "new folder "+it.to)
	case "trash":
		return uiText("plan_op_trash", map[string]any{"From": name(it.from)}, "trash "+it.from)
	}
	return safeLine(it.op.Op)
}

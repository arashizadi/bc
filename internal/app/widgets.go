package app

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Visual vocabulary shared by the footer, menus, and dialogs:
//   - controls (buttons, key caps) sit on a filled background, so they read as pressable;
//   - information (stats, labels, hints) is plain text in text/muted colors.

// keyCap renders a key name ("F5", "Enter") as a small filled cap.
func keyCap(k string) string {
	return lipgloss.NewStyle().Background(colKeyCap).Foreground(colKeyCapText).Bold(true).Render(k)
}

// buttonChip renders a clickable control. A pressed (selected) button uses the key-cap
// colors so the current choice stands out among its neighbours.
func buttonChip(label string, pressed bool) string {
	st := lipgloss.NewStyle().Background(colButton).Foreground(colButtonText).Padding(0, 1)
	if pressed {
		st = st.Background(colKeyCap).Foreground(colKeyCapText).Bold(true)
	}
	return st.Render(label)
}

// fnButton is one function-key button of width w: the key cap followed by its label on a
// button background. A blank label draws a dimmed, inactive slot.
func fnButton(key, label string, w int) string {
	capW := ansi.StringWidth(key)
	labelW := max(0, w-capW)
	kc := keyCap(key)
	if label == "" {
		return lipgloss.NewStyle().Foreground(colMuted).Render(key) + strings.Repeat(" ", labelW)
	}
	text := " " + ansi.Truncate(label, max(0, labelW-2), "…")
	pad := max(0, labelW-ansi.StringWidth(text)-1)
	body := lipgloss.NewStyle().Background(colButton).Foreground(colButtonText).Render(text + strings.Repeat(" ", pad))
	if labelW == 0 {
		return kc
	}
	return kc + body + " "
}

// fnButtonTight is fnButton without the "F" and the gaps, for narrow terminals.
func fnButtonTight(key, label string, w int) string {
	labelW := max(0, w-ansi.StringWidth(key))
	if label == "" {
		return mutedText(key) + strings.Repeat(" ", labelW)
	}
	return keyCap(key) + lipgloss.NewStyle().Background(colButton).Foreground(colButtonText).
		Render(fitCut(label, labelW))
}

// fitCut cuts or pads s to w cells, without an ellipsis.
func fitCut(s string, w int) string {
	s = ansi.Truncate(s, w, "")
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// keyHints renders "key, description" pairs as key caps with plain descriptions, wrapped
// to width w.
func keyHints(w int, pairs ...string) string {
	items := make([]string, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i] == "" {
			items = append(items, mutedText(pairs[i+1]))
			continue
		}
		items = append(items, keyCap(" "+pairs[i]+" ")+" "+mutedText(pairs[i+1]))
	}
	return flowItems(w, items)
}

// flowItems places items side by side, starting a new line when the next one does not fit.
func flowItems(w int, items []string) string {
	var lines []string
	line, lineW := "", 0
	for _, item := range items {
		itemW := ansi.StringWidth(item)
		if itemW > w {
			item, itemW = ansi.Truncate(item, w, "…"), w
		}
		if lineW > 0 && lineW+3+itemW > w {
			lines = append(lines, line)
			line, lineW = "", 0
		}
		if lineW > 0 {
			line += "   "
			lineW += 3
		}
		line += item
		lineW += itemW
	}
	if line != "" {
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// hintBar turns a template hint such as "Enter: confirm  Esc: close" into key hints.
// Text that does not follow the "key: description" pattern is shown as-is.
func hintBar(hint string, w int) string {
	var pairs []string
	for part := range strings.SplitSeq(hint, "  ") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, d, ok := strings.Cut(part, ": ")
		if !ok || ansi.StringWidth(k) > 24 {
			pairs = append(pairs, "", part)
			continue
		}
		pairs = append(pairs, k, d)
	}
	return keyHints(w, pairs...)
}

func mutedText(s string) string {
	return lipgloss.NewStyle().Foreground(colMuted).Render(s)
}

// stepper shows a value that can be decreased/increased.
func stepper(v string) string {
	arrow := lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	return arrow.Render("◂") + buttonChip(v, true) + arrow.Render("▸")
}

// modalTitle is a dialog's heading: the title in the accent color over a thin rule.
func modalTitle(title string, w int) string {
	t := lipgloss.NewStyle().Bold(true).Foreground(colAccent).Render(ansi.Truncate(title, w, "…"))
	rule := lipgloss.NewStyle().Foreground(colBorderUnfocused).Render(strings.Repeat("─", max(1, w)))
	return t + "\n" + rule
}

// frame is a box style for drawBox with the small part of the Lip Gloss style API the UI
// uses (Padding, Render), so frames are drawn by concatenation instead of re-measuring.
type frame struct {
	spec boxSpec
	w    int
}

func (f frame) Padding(y, x int) frame {
	f.spec.padY, f.spec.padX = y, x
	return f
}

func (f frame) Render(s string) string { return drawBox(s, f.w, f.spec) }

// modalFrame is the frame shared by dialogs; w is the total width including the border.
func modalFrame(w int) frame {
	return frame{spec: boxSpec{border: lipgloss.RoundedBorder(), fg: colAccent, bg: colModalBg, padX: 2, padY: 1}, w: w}
}

// sectionFrame is the thin frame used inside dialogs (monitor cards, help columns).
func sectionFrame(w int) frame {
	return frame{spec: boxSpec{border: lipgloss.NormalBorder(), fg: colBorderUnfocused, padX: 1}, w: w}
}

// menuRow renders one option in a vertical menu. The selected option is a full-width
// highlighted bar with a marker, so the choice is obvious at a glance. An option written as
// "label<tab>value" shows the value (a key, a setting) in a column at the right.
func menuRow(option string, selected bool, w int) string {
	label, value, _ := strings.Cut(option, "\t")
	value = ansi.Truncate(safeName(value), max(0, w/2), "…")
	room := max(1, w-3)
	if value != "" {
		room = max(1, room-cellWidth(value)-3)
	}
	label = ansi.Truncate(safeName(label), room, "…")
	pad := strings.Repeat(" ", max(0, w-3-cellWidth(label)-cellWidth(value)-1))
	if selected {
		return sgrCursor.wrap(" ▸ " + label + pad + value + " ")
	}
	if value == "" {
		return "   " + label
	}
	return "   " + label + pad + sgrMuted.wrap(value)
}

// onOff is the value column of a setting that is on or off.
func onOff(on bool) string {
	if on {
		return uiText("val_on", nil, "on")
	}
	return uiText("val_off", nil, "off")
}

package app

import (
	"path/filepath"
	"strconv"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/trash"
)

// The Recycle Bin browser (Alt+R) lists the trash, newest first; Enter restores the item
// to where it was deleted from (into the active folder when the platform does not record
// that, as on macOS). An existing item is never replaced: a restored one gets a free name.

var trashItemsFn = trash.List

func (m *model) openTrashBrowser() {
	items, err := trashItemsFn()
	if err != nil {
		m.status = uiText("m_status_trash_list_failed", map[string]any{"Error": err.Error()}, "Cannot read the trash: "+err.Error())
		return
	}
	if len(items) == 0 {
		m.status = uiText("m_status_trash_empty", nil, "The trash is empty")
		return
	}
	m.trashItems = items
	picks := make([]pickItem, 0, len(items))
	for i, it := range items {
		from := filepath.Dir(it.OriginalPath)
		if it.OriginalPath == "" {
			from = "?"
		}
		size := humanSize(it.Size)
		if it.IsDir {
			size = uiText("conflict_folder", nil, "folder")
		}
		label := uiText("trash_item", map[string]any{
			"Name": safeName(it.Name), "From": safeName(from), "When": it.Deleted.Local().Format("2006-01-02 15:04"), "Size": size,
		}, it.Name)
		picks = append(picks, pickItem{Label: label, Value: strconv.Itoa(i)})
	}
	m.openPick(uiText("m_title_trash", map[string]any{"Count": len(items)}, "Trash"), picks, func(m *model, it pickItem) tea.Cmd {
		i, _ := strconv.Atoi(it.Value)
		if i < 0 || i >= len(m.trashItems) {
			return nil
		}
		item := m.trashItems[i]
		to := ""
		if item.OriginalPath == "" {
			to = m.active().Path // the platform does not know where it came from
		}
		dst, err := trashRestoreFn(item, to)
		if err != nil {
			m.status = uiText("m_status_restore_failed", map[string]any{"Error": err.Error()}, "Restore failed: "+err.Error())
			return nil
		}
		m.status = uiText("m_status_restored", map[string]any{"Path": safeName(dst)}, "Restored "+dst)
		m.refreshAll()
		return nil
	})
}

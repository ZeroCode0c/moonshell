package tui

import (
	"os"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/ZeroCode0c/moonshell/daemon"
	"github.com/ZeroCode0c/moonshell/i18n"
	"github.com/ZeroCode0c/moonshell/store"
)

// choiceItem is one entry in the generic choice modal.
type choiceItem struct {
	Key      string // single key shortcut shown to user
	Label    string
	Danger   bool // shown in red
	isSep    bool // visual separator; Key/Label/onSelect are ignored
	isHdr    bool // column header row; not selectable
	onSelect func(m *Model) tea.Cmd
}

// ── Choice modal ──────────────────────────────────────────────────────────────

func (m Model) updateChoice(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Up):
		m.choiceCursor = prevSelectable(m.choiceItems, m.choiceCursor)
	case key.Matches(msg, keys.Down):
		m.choiceCursor = nextSelectable(m.choiceItems, m.choiceCursor)
	case key.Matches(msg, keys.Confirm):
		if m.choiceCursor < len(m.choiceItems) {
			item := m.choiceItems[m.choiceCursor]
			if !item.isSep && !item.isHdr && item.onSelect != nil {
				return m, item.onSelect(&m)
			}
		}
	case key.Matches(msg, keys.Escape):
		if m.choiceOnEsc != nil {
			fn := m.choiceOnEsc
			m.choiceOnEsc = nil
			return m, fn(&m)
		}
		m.mode = modeNormal
		return m, nil
	default:
		// Case-sensitive match so e.g. 't' and 'T' are distinct keys.
		k := msg.String()
		for _, item := range m.choiceItems {
			if !item.isSep && !item.isHdr && k == item.Key {
				if item.onSelect != nil {
					return m, item.onSelect(&m)
				}
			}
		}
	}
	return m, nil
}

func prevSelectable(items []choiceItem, from int) int {
	for i := from - 1; i >= 0; i-- {
		if !items[i].isSep && !items[i].isHdr {
			return i
		}
	}
	return from
}

func nextSelectable(items []choiceItem, from int) int {
	for i := from + 1; i < len(items); i++ {
		if !items[i].isSep && !items[i].isHdr {
			return i
		}
	}
	return from
}

func firstSelectable(items []choiceItem) int {
	for i, item := range items {
		if !item.isSep && !item.isHdr {
			return i
		}
	}
	return 0
}

// sep returns a separator item.
func sep() choiceItem { return choiceItem{isSep: true} }

// hdr returns a column header item (non-selectable).
func hdr(label string) choiceItem { return choiceItem{isHdr: true, Label: label} }

// ── Unified menu modal ────────────────────────────────────────────────────────

// openMenuModal builds the contextual command menu from normalCmds() — the single
// source of truth — so the menu always mirrors what direct keys do.
func (m Model) openMenuModal() (tea.Model, tea.Cmd) {
	cmds := m.normalCmds()
	items := make([]choiceItem, 0, len(cmds))
	for _, uc := range cmds {
		if uc.IsSep() {
			items = append(items, sep())
			continue
		}
		uc := uc // capture loop variable
		items = append(items, choiceItem{
			Key:    uc.Key,
			Label:  uc.Label,
			Danger: uc.Danger,
			onSelect: func(m *Model) tea.Cmd {
				if uc.Exec == nil {
					return nil
				}
				prevTitle := m.choiceTitle
				c := uc.Exec(m)
				// Several Exec funcs (edit, delete, template/host managers…)
				// navigate to a *different* modeChoice screen — recognizable
				// because they set a new choiceTitle. Only auto-close back to
				// normal when Exec left this menu's own title in place (i.e.
				// it just fired a command, like run/pause/duplicate, and
				// expects the menu to close). Without this check, every
				// submenu opened from "?" got its own mode/title clobbered
				// back to modeNormal right after being set, one line below.
				if m.mode == modeChoice && m.choiceTitle == prevTitle {
					m.mode = modeNormal
				}
				return c
			},
		})
	}

	title := i18n.T("menu.title")
	if len(m.tasks) > 0 {
		t := m.tasks[m.cursor]
		title = "#" + m.taskNum(t.ID) + " " + t.DisplayName()
	}
	m.choiceTitle = title
	m.choiceHostPicker = false
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceOnEsc = nil
	m.choiceItems = items
	m.choiceCursor = firstSelectable(items)
	m.modalRefresh = nil
	m.mode = modeChoice
	return m, nil
}

// ── Edit / delete modal helpers ───────────────────────────────────────────────

// setupEditModal configures the choice modal for task editing.
func (m *Model) setupEditModal() {
	if len(m.tasks) == 0 {
		return
	}
	t := m.tasks[m.cursor]
	taskID := t.ID
	taskCmd := t.Command
	taskWD := t.WorkDir
	if taskWD == "" && t.HostID == "" {
		taskWD, _ = os.Getwd()
	}
	taskDeps := append([]string(nil), t.DependsOn...)
	isDraft := t.Status == store.StatusDraft

	m.choiceTitle = i18n.T("edit.title", "num", m.taskNum(taskID), "name", t.DisplayName())
	m.choiceHostPicker = false
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceCursor = 0

	items := []choiceItem{
		{
			Key:   "e",
			Label: i18n.T("edit.command"),
			onSelect: func(m *Model) tea.Cmd {
				m.cmdEditID = taskID
				m.cmdInput.SetValue(taskCmd)
				m.cmdInput.CursorEnd()
				m.cmdInput.Placeholder = i18n.T("placeholder.command")
				m.mode = modeEditCmd
				return m.cmdInput.Focus()
			},
		},
		{
			Key:   "w",
			Label: i18n.T("edit.workdir"),
			onSelect: func(m *Model) tea.Cmd {
				m.wdEditTaskID = taskID
				m.wdInput.SetValue(taskWD)
				m.wdInput.CursorEnd()
				m.mode = modeWorkDir
				return m.wdInput.Focus()
			},
		},
		{
			Key:   "A",
			Label: i18n.T("edit.deps"),
			onSelect: func(m *Model) tea.Cmd {
				m.depTaskID = taskID
				m.depCursor = 0
				m.depSelected = taskDeps
				m.mode = modeDep
				return nil
			},
		},
	}

	// Only DRAFT tasks can have their host changed.
	if isDraft && len(m.hosts) > 0 {
		currentHost := m.hostAlias(t.HostID)
		items = append(items, sep())
		items = append(items, choiceItem{
			Key:   "h",
			Label: i18n.T("edit.host", "host", currentHost),
			onSelect: func(m *Model) tea.Cmd {
				m.setupChangeHostPicker(taskID)
				return nil
			},
		})
	}

	m.modalRefresh = nil
	m.choiceItems = items
	m.mode = modeChoice
}

// setupDeleteModal configures the choice modal for delete confirmation.
func (m *Model) setupDeleteModal() {
	if len(m.tasks) == 0 {
		return
	}
	t := m.tasks[m.cursor]
	taskID := t.ID
	idx := m.cursor

	var dependents []string
	for _, other := range m.tasks {
		if other.ID == taskID {
			continue
		}
		for _, dep := range other.DependsOn {
			if dep == taskID {
				dependents = append(dependents, "#"+m.taskNum(other.ID)+" "+other.DisplayName())
				break
			}
		}
	}

	m.choiceTitle = i18n.T("delete.title", "num", m.taskNum(taskID), "name", t.DisplayName())
	m.choiceHostPicker = false
	m.choiceInfo = nil
	m.choiceDanger = false
	if len(dependents) > 0 {
		m.choiceInfo = append([]string{i18n.T("delete.blocks")}, dependents...)
		m.choiceDanger = true
	}
	m.choiceCursor = 0
	m.choiceItems = []choiceItem{
		{
			Key:    "y",
			Label:  i18n.T("delete.yes"),
			Danger: len(dependents) > 0,
			onSelect: func(m *Model) tea.Cmd {
				_ = m.client.Send(daemon.Cmd{Type: daemon.CmdRemoveTask, ID: taskID})
				if idx < len(m.tasks) && m.tasks[idx].ID == taskID {
					m.tasks = append(m.tasks[:idx], m.tasks[idx+1:]...)
					m.clampCursor()
				}
				m.mode = modeNormal
				return nil
			},
		},
		{
			Key:   "n",
			Label: i18n.T("delete.no"),
			onSelect: func(m *Model) tea.Cmd {
				m.mode = modeNormal
				return nil
			},
		},
	}
	m.modalRefresh = nil
	m.mode = modeChoice
}

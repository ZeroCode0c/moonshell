package tui

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ZeroCode0c/moonshell/daemon"
	"github.com/ZeroCode0c/moonshell/i18n"
	"github.com/ZeroCode0c/moonshell/store"
	"github.com/ZeroCode0c/moonshell/tuikit/layout"
)

// ── Template helpers ──────────────────────────────────────────────────────────

// setupTemplatePicker configures the choice modal to list templates as a table.
func (m *Model) setupTemplatePicker() {
	cmdW := 41 - tmplNameW - 2 // labelW(41) - nameW - "  "(2)

	items := make([]choiceItem, 0, len(m.templates)+3)

	if len(m.templates) > 0 {
		items = append(items, hdr(layout.PadRight(i18n.T("col.name"), tmplNameW)+"  "+i18n.T("col.command")))
	}

	for i, tmpl := range m.templates {
		t := tmpl
		nameField := layout.Truncate(t.Name, tmplNameW)
		cmdField := layout.Truncate(t.Command, cmdW)
		items = append(items, choiceItem{
			Key:   fmt.Sprintf("%d", (i+1)%10),
			Label: fmt.Sprintf("%-*s  %s", tmplNameW, nameField, cmdField),
			onSelect: func(m *Model) tea.Cmd {
				wd := t.WorkDir
				if wd == "" {
					wd, _ = os.Getwd()
				}
				task := &store.Task{
					Command: t.Command,
					WorkDir: wd,
					Shell:   t.Shell,
					Env:     t.Env,
					Status:  store.StatusDraft,
				}
				_ = m.client.Send(daemon.Cmd{Type: daemon.CmdAddTask, Task: task})
				m.mode = modeNormal
				return nil
			},
		})
	}
	if len(m.templates) > 0 {
		items = append(items, sep())
	}
	items = append(items, choiceItem{
		Key:   "M",
		Label: i18n.T("template.manage"),
		onSelect: func(m *Model) tea.Cmd {
			m.choiceOnEsc = func(m *Model) tea.Cmd {
				m.setupTemplatePicker()
				return nil
			}
			m.setupTemplateManager()
			return nil
		},
	})
	m.choiceTitle = i18n.T("template.title")
	m.choiceHostPicker = false
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceOnEsc = nil
	m.choiceItems = items
	m.choiceCursor = firstSelectable(items)
	m.modalRefresh = nil
	m.mode = modeChoice
}

// setupTemplateManager shows all templates as a table; selecting one opens its action sub-menu.
func (m *Model) setupTemplateManager() {
	cmdW := 41 - tmplNameW - 2

	items := make([]choiceItem, 0, len(m.templates)+4)

	if len(m.templates) > 0 {
		items = append(items, hdr(layout.PadRight(i18n.T("col.name"), tmplNameW)+"  "+i18n.T("col.command")))
	}

	for i, tmpl := range m.templates {
		t := tmpl
		nameField := layout.Truncate(t.Name, tmplNameW)
		cmdField := layout.Truncate(t.Command, cmdW)
		items = append(items, choiceItem{
			Key:   fmt.Sprintf("%d", (i+1)%10),
			Label: fmt.Sprintf("%-*s  %s", tmplNameW, nameField, cmdField),
			onSelect: func(m *Model) tea.Cmd {
				m.setupTemplateActions(t)
				return nil
			},
		})
	}
	items = append(items, sep())
	items = append(items, choiceItem{
		Key:   "q",
		Label: i18n.T("common.close"),
		onSelect: func(m *Model) tea.Cmd {
			m.choiceOnEsc = nil
			m.mode = modeNormal
			return nil
		},
	})
	m.choiceTitle = i18n.T("template.manager_title", "n", len(m.templates))
	m.choiceHostPicker = false
	m.choiceInfo = nil
	if len(m.templates) == 0 {
		m.choiceInfo = []string{i18n.T("template.empty1"), i18n.T("template.empty2")}
	}
	m.choiceDanger = false
	m.choiceOnEsc = nil // ESC from manager → normal
	m.choiceItems = items
	m.choiceCursor = firstSelectable(items)
	m.modalRefresh = nil
	m.mode = modeChoice
}

// setupTemplateActions shows rename/edit/delete actions for one template.
// ESC returns to the manager list.
func (m *Model) setupTemplateActions(t *store.Template) {
	m.choiceOnEsc = func(m *Model) tea.Cmd {
		m.setupTemplateManager()
		return nil
	}
	m.choiceTitle = t.Name
	m.choiceHostPicker = false
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceCursor = 0
	m.modalRefresh = nil
	m.choiceItems = []choiceItem{
		{
			Key:   "n",
			Label: i18n.T("template.rename"),
			onSelect: func(m *Model) tea.Cmd {
				cp := *t
				m.pendingTemplate = &cp
				m.cmdInput.SetValue(t.Name)
				m.cmdInput.CursorEnd()
				m.cmdInput.Placeholder = i18n.T("placeholder.template_name")
				m.afterInputCmd = func(m *Model) tea.Cmd {
					m.setupTemplateManager()
					return nil
				}
				m.mode = modeTemplateName
				return m.cmdInput.Focus()
			},
		},
		{
			Key:   "e",
			Label: i18n.T("template.edit_cmd"),
			onSelect: func(m *Model) tea.Cmd {
				cp := *t
				m.pendingTemplate = &cp
				m.cmdInput.SetValue(t.Command)
				m.cmdInput.CursorEnd()
				m.cmdInput.Placeholder = i18n.T("placeholder.command")
				m.afterInputCmd = func(m *Model) tea.Cmd {
					m.setupTemplateManager()
					return nil
				}
				m.mode = modeTemplateEditCmd
				return m.cmdInput.Focus()
			},
		},
		{
			Key:    "d",
			Label:  i18n.T("template.delete"),
			Danger: true,
			onSelect: func(m *Model) tea.Cmd {
				_ = m.client.Send(daemon.Cmd{Type: daemon.CmdRemoveTemplate, ID: t.ID})
				for i, tmpl := range m.templates {
					if tmpl.ID == t.ID {
						m.templates = append(m.templates[:i], m.templates[i+1:]...)
						break
					}
				}
				m.setupTemplateManager()
				return nil
			},
		},
		sep(),
		{
			Key:   "q",
			Label: i18n.T("common.back"),
			onSelect: func(m *Model) tea.Cmd {
				m.setupTemplateManager()
				return nil
			},
		},
	}
	m.mode = modeChoice
}

// startSaveTemplate transitions to modeTemplateName for the current task.
// Also callable from within onSelect callbacks (where *Model is available).
func (m *Model) startSaveTemplate() tea.Cmd {
	if len(m.tasks) == 0 {
		return nil
	}
	t := m.tasks[m.cursor]
	m.pendingTemplate = &store.Template{
		Command: t.Command,
		WorkDir: t.WorkDir,
		Shell:   t.Shell,
		Env:     t.Env,
	}
	m.cmdInput.SetValue("")
	m.cmdInput.Placeholder = i18n.T("placeholder.template_name")
	m.mode = modeTemplateName
	return m.cmdInput.Focus()
}

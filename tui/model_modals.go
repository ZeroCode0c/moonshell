package tui

import (
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/ZeroCode0c/moonshell/daemon"
	"github.com/ZeroCode0c/moonshell/i18n"
)

// Single-field input modes (add task, edit command, pool size, workdir,
// template name/command) plus the pre-commit warning modal. Each of these
// follows the same shape: Confirm validates+sends+returns to normal, Escape
// discards+returns to normal, anything else forwards to the textinput.

// ── Add mode ──────────────────────────────────────────────────────────────────

func (m Model) updateAdd(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Confirm):
		val := strings.TrimSpace(m.cmdInput.Value())
		m.cmdInput.Blur()
		if val == "" {
			m.mode = modeNormal
			return m, nil
		}
		task := parseInput(val, m.tasks)
		// If remote hosts are configured, let the user pick where to run.
		if len(m.hosts) > 0 {
			m.pendingAddTask = task
			m.setupAddHostPicker()
			return m, nil
		}
		_ = m.client.Send(daemon.Cmd{Type: daemon.CmdAddTask, Task: task})
		m.mode = modeNormal
		return m, nil
	case key.Matches(msg, keys.Escape):
		m.mode = modeNormal
		m.cmdInput.Blur()
		return m, nil
	}
	var cmd tea.Cmd
	m.cmdInput, cmd = m.cmdInput.Update(msg)
	return m, cmd
}

// ── Edit command mode ─────────────────────────────────────────────────────────

func (m Model) updateEditCmd(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Confirm):
		val := strings.TrimSpace(m.cmdInput.Value())
		if val != "" && m.cmdEditID != "" {
			_ = m.client.Send(daemon.Cmd{Type: daemon.CmdSetCommand, ID: m.cmdEditID, Command: val})
		}
		m.cmdEditID = ""
		m.mode = modeNormal
		m.cmdInput.Blur()
		return m, nil
	case key.Matches(msg, keys.Escape):
		m.cmdEditID = ""
		m.mode = modeNormal
		m.cmdInput.Blur()
		return m, nil
	}
	var cmd tea.Cmd
	m.cmdInput, cmd = m.cmdInput.Update(msg)
	return m, cmd
}

// ── Pool mode ─────────────────────────────────────────────────────────────────

func (m Model) updatePool(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Confirm), key.Matches(msg, keys.Escape):
		if n, err := strconv.Atoi(m.poolInput.Value()); err == nil && n > 0 {
			_ = m.client.Send(daemon.Cmd{Type: daemon.CmdSetPool, Size: n})
		}
		m.mode = modeNormal
		m.poolInput.Blur()
		return m, nil
	}
	var cmd tea.Cmd
	m.poolInput, cmd = m.poolInput.Update(msg)
	return m, cmd
}

// ── WorkDir mode ──────────────────────────────────────────────────────────────

func (m Model) updateWorkDir(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Confirm):
		if m.wdEditTaskID != "" {
			dir := strings.TrimSpace(m.wdInput.Value())
			if strings.HasPrefix(dir, "~/") {
				home, _ := os.UserHomeDir()
				dir = home + dir[1:]
			}
			m.wdInput.Blur()
			taskID := m.wdEditTaskID
			m.wdEditTaskID = ""
			sendCmd := daemon.Cmd{Type: daemon.CmdSetWorkDir, ID: taskID, WorkDir: dir}
			if dir != "" {
				if _, err := os.Stat(dir); os.IsNotExist(err) {
					m.mode = modeNormal
					return m.enterWarn([]Warning{{warnCatWorkDir, i18n.T("warn.dir_missing", "dir", dir)}}, sendCmd)
				}
			}
			_ = m.client.Send(sendCmd)
			m.mode = modeNormal
		}
		return m, nil
	case key.Matches(msg, keys.Escape):
		m.wdEditTaskID = ""
		m.mode = modeNormal
		m.wdInput.Blur()
		return m, nil
	}
	var cmd tea.Cmd
	m.wdInput, cmd = m.wdInput.Update(msg)
	return m, cmd
}

// ── Template name mode ────────────────────────────────────────────────────────

func (m Model) updateTemplateName(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	finish := func(save bool) (tea.Model, tea.Cmd) {
		if save {
			name := strings.TrimSpace(m.cmdInput.Value())
			if name != "" && m.pendingTemplate != nil {
				m.pendingTemplate.Name = name
				if m.pendingTemplate.ID != "" {
					_ = m.client.Send(daemon.Cmd{Type: daemon.CmdUpdateTemplate, Template: m.pendingTemplate})
					for i, t := range m.templates {
						if t.ID == m.pendingTemplate.ID {
							cp := *m.pendingTemplate
							m.templates[i] = &cp
							break
						}
					}
				} else {
					_ = m.client.Send(daemon.Cmd{Type: daemon.CmdAddTemplate, Template: m.pendingTemplate})
				}
			}
		}
		m.pendingTemplate = nil
		m.cmdInput.Placeholder = i18n.T("placeholder.command")
		m.cmdInput.Blur()
		if m.afterInputCmd != nil {
			fn := m.afterInputCmd
			m.afterInputCmd = nil
			return m, fn(&m)
		}
		m.mode = modeNormal
		return m, nil
	}

	switch {
	case key.Matches(msg, keys.Confirm):
		return finish(true)
	case key.Matches(msg, keys.Escape):
		return finish(false)
	}
	var cmd tea.Cmd
	m.cmdInput, cmd = m.cmdInput.Update(msg)
	return m, cmd
}

// ── Template edit-command mode ────────────────────────────────────────────────

func (m Model) updateTemplateEditCmd(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	finish := func(save bool) (tea.Model, tea.Cmd) {
		if save {
			cmdText := strings.TrimSpace(m.cmdInput.Value())
			if cmdText != "" && m.pendingTemplate != nil {
				m.pendingTemplate.Command = cmdText
				_ = m.client.Send(daemon.Cmd{Type: daemon.CmdUpdateTemplate, Template: m.pendingTemplate})
				for i, t := range m.templates {
					if t.ID == m.pendingTemplate.ID {
						cp := *m.pendingTemplate
						m.templates[i] = &cp
						break
					}
				}
			}
		}
		m.pendingTemplate = nil
		m.cmdInput.Placeholder = i18n.T("placeholder.command")
		m.cmdInput.Blur()
		if m.afterInputCmd != nil {
			fn := m.afterInputCmd
			m.afterInputCmd = nil
			return m, fn(&m)
		}
		m.mode = modeNormal
		return m, nil
	}

	switch {
	case key.Matches(msg, keys.Confirm):
		return finish(true)
	case key.Matches(msg, keys.Escape):
		return finish(false)
	}
	var cmd tea.Cmd
	m.cmdInput, cmd = m.cmdInput.Update(msg)
	return m, cmd
}

// ── Sudo mode ─────────────────────────────────────────────────────────────────

func (m Model) updateSudo(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Confirm):
		pw := m.sudoInput.Value()
		m.sudoInput.SetValue("")
		m.sudoInput.Blur()
		m.mode = modeNormal
		if pw != "" {
			_ = m.client.Send(daemon.Cmd{Type: daemon.CmdSudoAuth, Password: pw})
		}
		return m, nil
	case key.Matches(msg, keys.Escape):
		m.sudoInput.SetValue("")
		m.sudoInput.Blur()
		m.mode = modeNormal
		return m, nil
	}
	var cmd tea.Cmd
	m.sudoInput, cmd = m.sudoInput.Update(msg)
	return m, cmd
}

// ── Warn mode ─────────────────────────────────────────────────────────────────

func (m Model) enterWarn(warns []Warning, cmds ...daemon.Cmd) (tea.Model, tea.Cmd) {
	m.warns = warns
	m.warnCmds = cmds
	m.mode = modeWarn
	return m, nil
}

func (m Model) updateWarn(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Confirm):
		for _, cmd := range m.warnCmds {
			_ = m.client.Send(cmd)
		}
		m.warns = nil
		m.warnCmds = nil
		m.mode = modeNormal
	case key.Matches(msg, keys.Escape):
		m.warns = nil
		m.warnCmds = nil
		m.mode = modeNormal
	}
	return m, nil
}

package tui

import (
	"os"
	"strconv"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ZeroCode0c/moonshell/daemon"
	"github.com/ZeroCode0c/moonshell/i18n"
	"github.com/ZeroCode0c/moonshell/store"
	"github.com/ZeroCode0c/moonshell/tuikit/commands"
)

// UICmd is an alias for the generic Cmd type bound to this app's Model.
type UICmd = commands.Cmd[Model]

// uiSep returns a visual separator between command groups.
func uiSep() UICmd { return commands.Sep[Model]() }

// normalCmds returns all commands available in normal mode, filtered by context.
// This is the single source of truth: updateNormal and openMenuModal both use it.
func (m *Model) normalCmds() commands.Set[Model] {
	var cmds commands.Set[Model]
	add := func(c UICmd) { cmds = append(cmds, c) }

	// ── Task execution (context-sensitive) ───────────────────────────────────
	add(UICmd{Key: "a", Label: i18n.T("cmd.add"), Exec: func(m *Model) tea.Cmd {
		m.mode = modeAdd
		m.cmdInput.SetValue("")
		m.cmdInput.Placeholder = i18n.T("placeholder.command")
		return m.cmdInput.Focus()
	}})

	if len(m.tasks) > 0 {
		t := m.tasks[m.cursor]
		switch {
		case t.Status == store.StatusDraft || t.Status == store.StatusBlocked:
			add(UICmd{Key: "r", Label: i18n.T("cmd.run"), Exec: func(m *Model) tea.Cmd {
				if len(m.tasks) == 0 {
					return nil
				}
				t := m.tasks[m.cursor]
				cmd := daemon.Cmd{Type: daemon.CmdCommitTask, ID: t.ID}
				if warns := validateTask(t); len(warns) > 0 {
					nm, c := m.enterWarn(warns, cmd)
					*m = nm.(Model)
					return c
				}
				_ = m.client.Send(cmd)
				return nil
			}})
		case t.Status == store.StatusRunning:
			add(UICmd{Key: "p", Label: i18n.T("cmd.pause"), Exec: sendCurrentTaskCmd(daemon.CmdPauseTask)})
			add(UICmd{Key: "x", Label: i18n.T("cmd.cancel"), Danger: true, Exec: sendCurrentTaskCmd(daemon.CmdCancelTask)})
		case t.Status == store.StatusPaused:
			add(UICmd{Key: "p", Label: i18n.T("cmd.resume"), Exec: sendCurrentTaskCmd(daemon.CmdResumeTask)})
			add(UICmd{Key: "x", Label: i18n.T("cmd.cancel"), Danger: true, Exec: sendCurrentTaskCmd(daemon.CmdCancelTask)})
		case t.Status != store.StatusDraft && !t.Status.IsActive():
			add(UICmd{Key: "b", Label: i18n.T("cmd.reset"), Exec: sendCurrentTaskCmd(daemon.CmdResetTask)})
		}

		hasDrafts := false
		for _, tt := range m.tasks {
			if tt.Status == store.StatusDraft {
				hasDrafts = true
				break
			}
		}
		if hasDrafts {
			add(UICmd{Key: "R", Label: i18n.T("cmd.run_all"), Exec: func(m *Model) tea.Cmd {
				var drafts []*store.Task
				for _, tt := range m.tasks {
					if tt.Status == store.StatusDraft {
						drafts = append(drafts, tt)
					}
				}
				var allWarns []Warning
				for _, tt := range drafts {
					allWarns = append(allWarns, validateTask(tt)...)
				}
				allWarns = append(allWarns, CheckOutputConflicts(drafts)...)
				if len(allWarns) > 0 {
					nm, c := m.enterWarn(allWarns, daemon.Cmd{Type: daemon.CmdCommitAll})
					*m = nm.(Model)
					return c
				}
				_ = m.client.Send(daemon.Cmd{Type: daemon.CmdCommitAll})
				return nil
			}})
		}
	}

	// ── Task management ──────────────────────────────────────────────────────
	if len(m.tasks) > 0 {
		add(uiSep())
		add(UICmd{Key: "m", Label: i18n.T("cmd.edit"), Exec: func(m *Model) tea.Cmd {
			if len(m.tasks) > 0 {
				m.setupEditModal()
			}
			return nil
		}})
		add(UICmd{Key: "A", Label: i18n.T("cmd.edit_deps"), Exec: func(m *Model) tea.Cmd {
			if len(m.tasks) == 0 {
				return nil
			}
			t := m.tasks[m.cursor]
			m.depTaskID = t.ID
			m.depCursor = 0
			m.depSelected = append([]string(nil), t.DependsOn...)
			m.mode = modeDep
			return nil
		}})
		add(UICmd{Key: "y", Label: i18n.T("cmd.duplicate"), Exec: func(m *Model) tea.Cmd {
			if len(m.tasks) > 0 {
				m.duplicateTask(m.tasks[m.cursor])
			}
			return nil
		}})
		add(UICmd{Key: "d", Label: i18n.T("cmd.delete"), Danger: true, Exec: func(m *Model) tea.Cmd {
			if len(m.tasks) > 0 {
				m.setupDeleteModal()
			}
			return nil
		}})
		add(UICmd{Key: "T", Label: i18n.T("cmd.save_template"), Exec: func(m *Model) tea.Cmd {
			return m.startSaveTemplate()
		}})
	}

	// ── View ─────────────────────────────────────────────────────────────────
	add(uiSep())
	add(UICmd{Key: "l", Label: i18n.T("cmd.toggle_log"), Exec: func(m *Model) tea.Cmd {
		m.showLog = !m.showLog
		if m.showLog && len(m.tasks) > 0 {
			t := m.tasks[m.cursor]
			if len(m.logLines[t.ID]) == 0 && t.LogPath != "" {
				m.loadLogFromFile(t.ID, t.LogPath)
			}
		}
		return nil
	}})
	if len(m.tasks) > 0 && m.tasks[m.cursor].ErrMsg != "" {
		add(UICmd{Key: "e", Label: i18n.T("cmd.view_error"), Exec: func(m *Model) tea.Cmd {
			if len(m.tasks) > 0 {
				m.errorText = m.tasks[m.cursor].ErrMsg
				m.mode = modeError
			}
			return nil
		}})
	}
	add(UICmd{Key: "c", Label: i18n.T("cmd.copy_log"), Exec: func(m *Model) tea.Cmd {
		m.copyLogToClipboard()
		return nil
	}})
	add(UICmd{Key: "g", Label: i18n.T("cmd.dag"), Exec: func(m *Model) tea.Cmd {
		m.mode = modeDAG
		return nil
	}})

	// ── Templates ────────────────────────────────────────────────────────────
	// Always visible (like "H" for hosts below), not just once a template
	// already exists — otherwise there's no way to even discover template
	// management until you've saved one via "T" first.
	add(uiSep())
	add(UICmd{Key: "t", Label: i18n.T("cmd.use_template", "n", len(m.templates)), Exec: func(m *Model) tea.Cmd {
		m.setupTemplatePicker()
		return nil
	}})
	// Direct one-hop access to rename/edit/delete — otherwise it's buried
	// behind "use template" → "M" → pick one, three steps in.
	add(UICmd{Key: "M", Label: i18n.T("cmd.manage_templates", "n", len(m.templates)), Exec: func(m *Model) tea.Cmd {
		m.setupTemplateManager()
		return nil
	}})

	// ── System log ───────────────────────────────────────────────────────────
	add(uiSep())
	debugLabel := i18n.T("cmd.debug_log")
	if m.debugBadge > 0 {
		debugLabel = i18n.T("cmd.debug_log_unread", "n", m.debugBadge)
	}
	add(UICmd{Key: "D", Label: debugLabel, Exec: func(m *Model) tea.Cmd {
		m.debugBadge = 0
		m.debugScroll.Reset() // jump to latest on open
		m.mode = modeDebugLog
		return nil
	}})

	// ── Configuration ────────────────────────────────────────────────────────
	add(uiSep())
	add(UICmd{Key: "H", Label: i18n.T("cmd.hosts", "n", len(m.hosts)), Exec: func(m *Model) tea.Cmd {
		m.setupHostManager()
		return nil
	}})
	add(UICmd{Key: "P", Label: i18n.T("cmd.pool", "n", m.poolSize), Exec: func(m *Model) tea.Cmd {
		m.mode = modePool
		m.poolInput.SetValue(strconv.Itoa(m.poolSize))
		m.poolInput.CursorEnd()
		return m.poolInput.Focus()
	}})
	add(UICmd{Key: "w", Label: i18n.T("cmd.workdir"), Exec: func(m *Model) tea.Cmd {
		if len(m.tasks) == 0 {
			return nil
		}
		t := m.tasks[m.cursor]
		m.wdEditTaskID = t.ID
		wd := t.WorkDir
		if wd == "" {
			wd, _ = os.Getwd()
		}
		m.wdInput.SetValue(wd)
		m.wdInput.CursorEnd()
		m.mode = modeWorkDir
		return m.wdInput.Focus()
	}})

	// ── Sudo ─────────────────────────────────────────────────────────────────
	if m.sudoStatus == daemon.SudoRequired || m.sudoStatus == daemon.SudoFailed {
		add(uiSep())
		label := i18n.T("cmd.sudo")
		if m.sudoStatus == daemon.SudoFailed {
			label = i18n.T("cmd.sudo_failed")
		}
		add(UICmd{Key: "S", Label: label, Exec: func(m *Model) tea.Cmd {
			m.sudoInput.SetValue("")
			m.sudoInput.Placeholder = i18n.T("placeholder.password")
			m.mode = modeSudo
			return m.sudoInput.Focus()
		}})
	}

	// ── Quit ─────────────────────────────────────────────────────────────────
	add(uiSep())
	add(UICmd{Key: "q", Label: i18n.T("cmd.quit"), Exec: func(m *Model) tea.Cmd {
		m.client.Close()
		return tea.Quit
	}})
	add(UICmd{Key: "Q", Label: i18n.T("cmd.quit_stop"), Danger: true, Exec: func(m *Model) tea.Cmd {
		_ = m.client.Send(daemon.Cmd{Type: daemon.CmdShutdown})
		m.client.Close()
		return tea.Quit
	}})

	return cmds
}

// sendCurrentTaskCmd returns an Exec closure that sends cmdType for the
// currently selected task. Shared by pause/resume/cancel/reset, which differ
// only in which daemon command type to send. The len check is a deliberate
// re-guard: normalCmds() is built once per render, but Exec runs later on a
// keypress — by then the task list may have changed (e.g. the task was
// removed by an incoming StateSnapshot).
func sendCurrentTaskCmd(cmdType string) func(m *Model) tea.Cmd {
	return func(m *Model) tea.Cmd {
		if len(m.tasks) > 0 {
			_ = m.client.Send(daemon.Cmd{Type: cmdType, ID: m.tasks[m.cursor].ID})
		}
		return nil
	}
}

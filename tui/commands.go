package tui

import (
	"fmt"
	"os"
	"strconv"

	tea "github.com/charmbracelet/bubbletea"

	"shellscheduler/daemon"
	"shellscheduler/store"
)

// UICmd is a user-visible action: key shortcut, label, and what to do.
// It can also be a visual separator (Key=="").
type UICmd struct {
	Key    string
	Label  string
	Danger bool
	Exec   func(m *Model) tea.Cmd // nil on separators
}

func (c UICmd) isSep() bool { return c.Key == "" }

// uiSep returns a visual separator between command groups.
func uiSep() UICmd { return UICmd{} }

// normalCmds returns all commands available in normal mode, filtered by context.
// This is the single source of truth: updateNormal and openMenuModal both use it.
func (m *Model) normalCmds() []UICmd {
	var cmds []UICmd
	add := func(c UICmd) { cmds = append(cmds, c) }

	// ── Task execution (context-sensitive) ───────────────────────────────────
	add(UICmd{Key: "a", Label: "add new task", Exec: func(m *Model) tea.Cmd {
		m.mode = modeAdd
		m.cmdInput.SetValue("")
		m.cmdInput.Placeholder = "command…"
		return m.cmdInput.Focus()
	}})

	if len(m.tasks) > 0 {
		t := m.tasks[m.cursor]
		switch {
		case t.Status == store.StatusDraft || t.Status == store.StatusBlocked:
			add(UICmd{Key: "r", Label: "run (queue task)", Exec: func(m *Model) tea.Cmd {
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
			add(UICmd{Key: "p", Label: "pause", Exec: func(m *Model) tea.Cmd {
				if len(m.tasks) > 0 {
					_ = m.client.Send(daemon.Cmd{Type: daemon.CmdPauseTask, ID: m.tasks[m.cursor].ID})
				}
				return nil
			}})
			add(UICmd{Key: "x", Label: "cancel (keep task)", Danger: true, Exec: func(m *Model) tea.Cmd {
				if len(m.tasks) > 0 {
					_ = m.client.Send(daemon.Cmd{Type: daemon.CmdCancelTask, ID: m.tasks[m.cursor].ID})
				}
				return nil
			}})
		case t.Status == store.StatusPaused:
			add(UICmd{Key: "p", Label: "resume", Exec: func(m *Model) tea.Cmd {
				if len(m.tasks) > 0 {
					_ = m.client.Send(daemon.Cmd{Type: daemon.CmdResumeTask, ID: m.tasks[m.cursor].ID})
				}
				return nil
			}})
			add(UICmd{Key: "x", Label: "cancel (keep task)", Danger: true, Exec: func(m *Model) tea.Cmd {
				if len(m.tasks) > 0 {
					_ = m.client.Send(daemon.Cmd{Type: daemon.CmdCancelTask, ID: m.tasks[m.cursor].ID})
				}
				return nil
			}})
		case t.Status != store.StatusDraft && !t.Status.IsActive():
			add(UICmd{Key: "b", Label: "reset to draft", Exec: func(m *Model) tea.Cmd {
				if len(m.tasks) > 0 {
					_ = m.client.Send(daemon.Cmd{Type: daemon.CmdResetTask, ID: m.tasks[m.cursor].ID})
				}
				return nil
			}})
		}

		hasDrafts := false
		for _, tt := range m.tasks {
			if tt.Status == store.StatusDraft {
				hasDrafts = true
				break
			}
		}
		if hasDrafts {
			add(UICmd{Key: "R", Label: "run all drafts", Exec: func(m *Model) tea.Cmd {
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
		add(UICmd{Key: "m", Label: "edit…  (cmd · workdir · deps)", Exec: func(m *Model) tea.Cmd {
			if len(m.tasks) > 0 {
				m.setupEditModal()
			}
			return nil
		}})
		add(UICmd{Key: "A", Label: "edit deps (direct)", Exec: func(m *Model) tea.Cmd {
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
		add(UICmd{Key: "y", Label: "duplicate", Exec: func(m *Model) tea.Cmd {
			if len(m.tasks) > 0 {
				m.duplicateTask(m.tasks[m.cursor])
			}
			return nil
		}})
		add(UICmd{Key: "d", Label: "delete task", Danger: true, Exec: func(m *Model) tea.Cmd {
			if len(m.tasks) > 0 {
				m.setupDeleteModal()
			}
			return nil
		}})
		add(UICmd{Key: "T", Label: "save as template…", Exec: func(m *Model) tea.Cmd {
			return m.startSaveTemplate()
		}})
	}

	// ── View ─────────────────────────────────────────────────────────────────
	add(uiSep())
	add(UICmd{Key: "l", Label: "toggle log pane", Exec: func(m *Model) tea.Cmd {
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
		add(UICmd{Key: "e", Label: "view error", Exec: func(m *Model) tea.Cmd {
			if len(m.tasks) > 0 {
				m.errorText = m.tasks[m.cursor].ErrMsg
				m.mode = modeError
			}
			return nil
		}})
	}
	add(UICmd{Key: "c", Label: "copy log  (wl-copy)", Exec: func(m *Model) tea.Cmd {
		m.copyLogToClipboard()
		return nil
	}})
	add(UICmd{Key: "g", Label: "DAG view", Exec: func(m *Model) tea.Cmd {
		m.mode = modeDAG
		return nil
	}})

	// ── Templates ────────────────────────────────────────────────────────────
	if len(m.templates) > 0 {
		add(uiSep())
		add(UICmd{Key: "t", Label: fmt.Sprintf("use template…  (%d saved)", len(m.templates)), Exec: func(m *Model) tea.Cmd {
			m.setupTemplatePicker()
			return nil
		}})
	}

	// ── Configuration ────────────────────────────────────────────────────────
	add(uiSep())
	add(UICmd{Key: "H", Label: fmt.Sprintf("remote hosts…  (%d configured)", len(m.hosts)), Exec: func(m *Model) tea.Cmd {
		m.setupHostManager()
		return nil
	}})
	add(UICmd{Key: "P", Label: fmt.Sprintf("pool size  (now: %d)", m.poolSize), Exec: func(m *Model) tea.Cmd {
		m.mode = modePool
		m.poolInput.SetValue(strconv.Itoa(m.poolSize))
		m.poolInput.CursorEnd()
		return m.poolInput.Focus()
	}})
	add(UICmd{Key: "w", Label: "set working dir", Exec: func(m *Model) tea.Cmd {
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

	// ── Quit ─────────────────────────────────────────────────────────────────
	add(uiSep())
	add(UICmd{Key: "q", Label: "quit TUI  (daemon keeps running)", Exec: func(m *Model) tea.Cmd {
		m.client.Close()
		return tea.Quit
	}})
	add(UICmd{Key: "Q", Label: "quit + stop daemon", Danger: true, Exec: func(m *Model) tea.Cmd {
		_ = m.client.Send(daemon.Cmd{Type: daemon.CmdShutdown})
		m.client.Close()
		return tea.Quit
	}})

	return cmds
}

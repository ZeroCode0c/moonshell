package tui

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/ZeroCode0c/moonshell/daemon"
	"github.com/ZeroCode0c/moonshell/i18n"
	"github.com/ZeroCode0c/moonshell/store"
	"github.com/ZeroCode0c/moonshell/tasklog"
	"github.com/ZeroCode0c/moonshell/tuikit/widget"
)

// This file holds the Bubbletea Model itself and the core event loop
// (Update/handleEvent) plus generic helpers used across modes. Everything
// else is split by concern: model_modals.go (single-field input modes),
// model_choice.go (the generic choice-modal engine + task edit/delete
// setup), model_deps.go (dependency editor), model_debuglog.go (system
// event log), model_templates.go (template picker/manager), model_hosts.go
// (remote host management).

type mode int

const (
	modeNormal mode = iota
	modeAdd
	modePool
	modeWorkDir
	modeEditCmd
	modeTemplateName    // entering/editing a template name
	modeTemplateEditCmd // editing a template's command text
	modeChoice          // generic option picker
	modeWarn            // pre-commit warning modal
	modeError
	modeDAG
	modeDep          // dependency editor
	modeHostAlias    // step 1 of add-host: enter alias
	modeHostSSHAddr  // step 2 of add-host: enter SSH address
	modeInstalling   // showing install progress overlay
	modeDebugLog     // full-screen scrollable system event log
	modeSudo         // sudo password prompt
	modeDisconnected // terminal: daemon connection lost, WaitForEvent not re-armed
)

type Model struct {
	client  *Client
	scanner *bufio.Scanner

	tasks      []*store.Task
	templates  []*store.Template
	hosts      []*store.Host
	hostStatus map[string]string // hostID → "connected"|"offline"|"installing"|"connecting"
	poolSize   int
	cursor     int
	mode       mode

	// text inputs
	cmdInput  textinput.Model
	poolInput textinput.Model
	wdInput   textinput.Model

	// log pane: stores last 500 lines per task regardless of visibility
	showLog  bool
	logLines map[string][]string // taskID → lines

	// dependency editor — depSelected is isolated from m.tasks so that
	// incoming StateSnapshots don't overwrite in-progress edits.
	depTaskID   string   // task being edited
	depCursor   int      // cursor in the dep editor list
	depSelected []string // current dep selection (copy, not a reference into m.tasks)

	// generic choice modal
	choiceTitle  string
	choiceInfo   []string // extra info lines above items (danger-colored when choiceDanger)
	choiceDanger bool
	choiceItems  []choiceItem
	choiceCursor int
	// choiceHostPicker marks the "where does this task run" pickers, whose
	// footer hint differs. Every setup* function that sets choiceTitle also
	// sets this, so it can never leak from one modal into the next.
	choiceHostPicker bool

	// edit-existing-command mode (reuses cmdInput)
	cmdEditID string // task ID being edited; empty when adding new

	// workdir editor — stores the task ID so the correct task is updated even
	// if a state snapshot shifts m.cursor while the editor is open.
	wdEditTaskID string

	// template being named/renamed or having its command edited (modeTemplateName / modeTemplateEditCmd)
	pendingTemplate *store.Template

	// task waiting for host selection before being sent (after modeAdd)
	pendingAddTask *store.Task

	// host being added (modeHostAlias / modeHostSSHAddr)
	pendingHost *store.Host

	// install progress overlay
	installHostAlias string
	installMsg       string

	// choiceOnEsc overrides ESC in modeChoice (e.g. back to parent modal).
	// Cleared after use; nil means ESC → modeNormal.
	choiceOnEsc func(*Model) tea.Cmd

	// afterInputCmd is called after modeTemplateName / modeTemplateEditCmd confirms or cancels.
	// Cleared after use; nil means return to modeNormal.
	afterInputCmd func(*Model) tea.Cmd

	// pre-commit warning modal
	warns    []Warning    // shown in the modal (rendered per language)
	warnCmds []daemon.Cmd // commands to send if user ignores warnings

	// overlays
	errorText string

	// system event / debug log
	debugLog    []debugEntry
	debugBadge  int           // unread error count; shown in header; reset when debugLog is opened
	debugScroll widget.Scroll // bottom-anchored scroll for the debug log panel

	// log pane scroll
	logScroll widget.Scroll // bottom-anchored scroll for the task log panel

	// modalRefresh, when set, is called on each EvtStateSnapshot to refresh
	// the currently-open choice modal with live data.
	modalRefresh func(*Model)

	// sudo
	sudoStatus string          // "", SudoOK, SudoRequired, SudoUnavailable, SudoFailed
	sudoInput  textinput.Model // masked password field

	width  int
	height int
}

func New(client *Client, scanner *bufio.Scanner) Model {
	ci := textinput.New()
	ci.Placeholder = i18n.T("placeholder.command")
	ci.Width = 60

	pi := textinput.New()
	pi.Width = 4

	wi := textinput.New()
	wi.Placeholder = i18n.T("placeholder.workdir")
	wi.Width = 50

	si := textinput.New()
	si.Placeholder = i18n.T("placeholder.password")
	si.EchoMode = textinput.EchoPassword
	si.Width = 30

	return Model{
		client:     client,
		scanner:    scanner,
		tasks:      []*store.Task{},
		templates:  []*store.Template{},
		hosts:      []*store.Host{},
		hostStatus: make(map[string]string),
		logLines:   make(map[string][]string),
		cmdInput:   ci,
		poolInput:  pi,
		wdInput:    wi,
		sudoInput:  si,
	}
}

func (m Model) Init() tea.Cmd {
	return WaitForEvent(m.scanner)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case evtMsg:
		return m.handleEvent(daemon.Evt(msg))

	case connClosedMsg:
		// Terminal: deliberately do NOT call WaitForEvent again — the
		// scanner is dead and re-arming it would busy-loop forever pegging
		// a CPU core (sc.Scan() returns false instantly on every call once
		// the connection is closed).
		m.mode = modeDisconnected
		return m, nil

	case tea.KeyMsg:
		if msg.Type == tea.KeyCtrlC {
			m.client.Close()
			return m, tea.Quit
		}
		switch m.mode {
		case modeNormal:
			return m.updateNormal(msg)
		case modeAdd:
			return m.updateAdd(msg)
		case modePool:
			return m.updatePool(msg)
		case modeWorkDir:
			return m.updateWorkDir(msg)
		case modeEditCmd:
			return m.updateEditCmd(msg)
		case modeTemplateName:
			return m.updateTemplateName(msg)
		case modeTemplateEditCmd:
			return m.updateTemplateEditCmd(msg)
		case modeChoice:
			return m.updateChoice(msg)
		case modeDep:
			return m.updateDep(msg)
		case modeWarn:
			return m.updateWarn(msg)
		case modeHostAlias:
			return m.updateHostAlias(msg)
		case modeHostSSHAddr:
			return m.updateHostSSHAddr(msg)
		case modeInstalling:
			if key.Matches(msg, keys.Escape) {
				m.mode = modeNormal
			}
			return m, nil
		case modeError, modeDAG:
			if key.Matches(msg, keys.Escape) || key.Matches(msg, keys.Quit) {
				m.mode = modeNormal
			}
			return m, nil
		case modeDebugLog:
			return m.updateDebugLog(msg)
		case modeSudo:
			return m.updateSudo(msg)
		case modeDisconnected:
			if key.Matches(msg, keys.Quit) {
				m.client.Close()
				return m, tea.Quit
			}
			return m, nil
		}
	}
	return m, nil
}

// ── Event handling ────────────────────────────────────────────────────────────

// handleEvent processes one daemon event. It ALWAYS returns WaitForEvent so
// the scanner loop never stalls. Any command that must run alongside the
// next-event wait (e.g. textinput.Focus) is accumulated in `extra` and
// batched at the end. Never add an early return here — doing so would break
// the event loop until the user restarts the TUI.
func (m Model) handleEvent(evt daemon.Evt) (tea.Model, tea.Cmd) {
	var extra tea.Cmd

	switch evt.Type {
	case daemon.EvtStateSnapshot:
		m.tasks = evt.Tasks
		m.poolSize = evt.PoolSize
		if evt.Templates != nil {
			m.templates = evt.Templates
		}
		if evt.Hosts != nil {
			m.hosts = evt.Hosts
		}
		for id, status := range evt.HostStatus {
			m.hostStatus[id] = status
		}
		m.clampCursor()
		if m.modalRefresh != nil && m.mode == modeChoice {
			prev := m.choiceCursor
			m.modalRefresh(&m)
			if prev < len(m.choiceItems) && !m.choiceItems[prev].isSep && !m.choiceItems[prev].isHdr {
				m.choiceCursor = prev
			}
		}

	case daemon.EvtTaskUpdate:
		if evt.Task != nil {
			m.upsertTask(evt.Task)
			if evt.PoolSize > 0 {
				m.poolSize = evt.PoolSize
			}
		}

	case daemon.EvtError:
		if evt.Msg != "" {
			m.appendDebug(debugErr, evt.Msg)
		}

	case daemon.EvtHostStatus:
		for id, newStatus := range evt.HostStatus {
			oldStatus := m.hostStatus[id]
			m.hostStatus[id] = newStatus
			if oldStatus != newStatus {
				alias := m.hostAlias(id)
				switch newStatus {
				case daemon.HostConnected:
					m.appendDebug(debugInfo, i18n.T("host.connected_msg", "host", alias))
				case daemon.HostOffline:
					msg := i18n.T("host.offline_msg", "host", alias)
					if evt.Msg != "" && evt.HostID == id {
						msg = alias + ": " + evt.Msg
					}
					m.appendDebug(debugWarn, msg)
				}
			}
		}
		if evt.Msg != "" {
			for _, h := range m.hosts {
				if h.ID == evt.HostID {
					st := evt.HostStatus[evt.HostID]
					if st == daemon.HostInstalling || st == daemon.HostConnecting {
						m.appendDebug(debugInfo, h.Alias+": "+evt.Msg)
					}
					if m.mode == modeInstalling && m.installHostAlias == h.Alias {
						m.installMsg = evt.Msg
					}
					break
				}
			}
		}
		if st := evt.HostStatus[evt.HostID]; st == daemon.HostConnected && m.mode == modeInstalling {
			m.mode = modeNormal
		}

	case daemon.EvtLogLine:
		id := evt.TaskID
		m.logScroll.AdjustForNewLines(1)
		m.logLines[id] = append(m.logLines[id], evt.Line)
		if len(m.logLines[id]) > tasklog.LogRingCapacity {
			m.logLines[id] = m.logLines[id][len(m.logLines[id])-tasklog.LogRingCapacity:]
		}

	case daemon.EvtSudoStatus:
		prev := m.sudoStatus
		m.sudoStatus = evt.SudoStatus
		if evt.SudoStatus == daemon.SudoRequired && prev != daemon.SudoRequired {
			m.sudoInput.SetValue("")
			m.sudoInput.Placeholder = i18n.T("placeholder.password")
			m.mode = modeSudo
			extra = m.sudoInput.Focus() // batched below — does NOT skip WaitForEvent
		}
		if evt.SudoStatus == daemon.SudoOK && m.mode == modeSudo {
			m.mode = modeNormal
		}
	}

	return m, tea.Batch(extra, WaitForEvent(m.scanner))
}

func (m *Model) upsertTask(t *store.Task) {
	for i, existing := range m.tasks {
		if existing.ID == t.ID {
			m.tasks[i] = t
			return
		}
	}
	m.tasks = append(m.tasks, t)
}

func (m *Model) clampCursor() {
	if len(m.tasks) == 0 {
		m.cursor = 0
		return
	}
	if m.cursor >= len(m.tasks) {
		m.cursor = len(m.tasks) - 1
	}
}

// ── Normal mode ───────────────────────────────────────────────────────────────

// updateNormal handles keys in normal mode. Navigation and menu are hardcoded;
// all other actions are delegated to normalCmds() for a single source of truth.
func (m Model) updateNormal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	switch {
	case key.Matches(msg, keys.Up):
		if m.cursor > 0 {
			m.cursor--
			m.logScroll.Reset()
		}
	case key.Matches(msg, keys.Down):
		if m.cursor < len(m.tasks)-1 {
			m.cursor++
			m.logScroll.Reset()
		}
	case key.Matches(msg, keys.MoveUp):
		if m.cursor > 0 && len(m.tasks) > 0 {
			_ = m.client.Send(daemon.Cmd{Type: daemon.CmdMoveUp, ID: m.tasks[m.cursor].ID})
			m.cursor--
			m.logScroll.Reset()
		}
	case key.Matches(msg, keys.MoveDown):
		if m.cursor < len(m.tasks)-1 {
			_ = m.client.Send(daemon.Cmd{Type: daemon.CmdMoveDown, ID: m.tasks[m.cursor].ID})
			m.cursor++
			m.logScroll.Reset()
		}
	case key.Matches(msg, keys.Menu):
		return m.openMenuModal()
	case m.showLog && key.Matches(msg, keys.LogScrollUp):
		visibleRows := m.height - 6 // 4 header + 2 footer (mirrors viewLog)
		if visibleRows < 1 {
			visibleRows = 1
		}
		m.logScroll.Up(3)
		m.logScroll.Clamp(len(m.currentLogLines()), visibleRows)
	case m.showLog && key.Matches(msg, keys.LogScrollDown):
		m.logScroll.Down(3)
	default:
		if c, ok := m.normalCmds().Dispatch(k, &m); ok {
			return m, c
		}
	}
	return m, nil
}

// ── Helpers ───────────────────────────────────────────────────────────────────

// copyToClipboard pipes text to wl-copy. Shared by copyDebugToClipboard and
// copyLogToClipboard so the two don't drift on how clipboard errors (or lack
// of a Wayland session) are handled.
func copyToClipboard(text string) {
	cmd := exec.Command("wl-copy")
	cmd.Stdin = strings.NewReader(text)
	_ = cmd.Run()
}

func (m *Model) loadLogFromFile(taskID, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		m.logLines[taskID] = append(m.logLines[taskID], line)
	}
}

func (m *Model) currentLogLines() []string {
	if len(m.tasks) == 0 {
		return nil
	}
	t := m.tasks[m.cursor]
	lines := m.logLines[t.ID]
	if len(lines) == 0 && t.LogPath != "" {
		m.loadLogFromFile(t.ID, t.LogPath)
		lines = m.logLines[t.ID]
	}
	return lines
}

// copyLogToClipboard pipes the current task's log lines to wl-copy.
func (m *Model) copyLogToClipboard() {
	lines := m.currentLogLines()
	if len(lines) == 0 {
		return
	}
	copyToClipboard(strings.Join(lines, "\n"))
}

// parseInput creates a Task from user input.
// Supports "after:N,M" suffix where N/M can be task numbers (#1, 1) or raw IDs.
func parseInput(input string, tasks []*store.Task) *store.Task {
	cmd := input
	var deps []string

	lower := strings.ToLower(input)
	if idx := strings.LastIndex(lower, "after:"); idx >= 0 {
		afterStr := strings.TrimSpace(input[idx+6:])
		cmd = strings.TrimSpace(input[:idx])
		for _, raw := range strings.Split(afterStr, ",") {
			raw = strings.TrimSpace(strings.TrimPrefix(raw, "#"))
			if raw == "" {
				continue
			}
			if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= len(tasks) {
				deps = append(deps, tasks[n-1].ID)
			} else {
				deps = append(deps, raw)
			}
		}
	}

	cwd, _ := os.Getwd()
	return &store.Task{
		Command:   cmd,
		DependsOn: deps,
		WorkDir:   cwd,
		Status:    store.StatusDraft,
	}
}

// duplicateTask sends CmdAddTask with a DRAFT copy of src (no runtime fields).
func (m *Model) duplicateTask(src *store.Task) {
	var env map[string]string
	if len(src.Env) > 0 {
		env = make(map[string]string, len(src.Env))
		for k, v := range src.Env {
			env[k] = v
		}
	}
	_ = m.client.Send(daemon.Cmd{
		Type: daemon.CmdAddTask,
		Task: &store.Task{
			Command:   src.Command,
			WorkDir:   src.WorkDir,
			Shell:     src.Shell,
			Env:       env,
			DependsOn: append([]string(nil), src.DependsOn...),
			Status:    store.StatusDraft,
		},
	})
}

// taskNum returns the 1-based position string for a task ID, or "?" if not found.
func (m Model) taskNum(id string) string {
	for i, t := range m.tasks {
		if t.ID == id {
			return fmt.Sprintf("%d", i+1)
		}
	}
	return "?"
}

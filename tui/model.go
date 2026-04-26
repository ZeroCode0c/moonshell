package tui

import (
	"bufio"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"shellscheduler/daemon"
	"shellscheduler/store"
	"shellscheduler/tui/layout"
)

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
	modeDep         // dependency editor
	modeHostAlias   // step 1 of add-host: enter alias
	modeHostSSHAddr // step 2 of add-host: enter SSH address
	modeInstalling  // showing install progress overlay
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
	warnLines []string     // formatted warning strings
	warnCmds  []daemon.Cmd // commands to send if user ignores warnings

	// overlays
	errorText string

	width  int
	height int
}

func New(client *Client, scanner *bufio.Scanner) Model {
	ci := textinput.New()
	ci.Placeholder = "command…"
	ci.Width = 60

	pi := textinput.New()
	pi.Width = 4

	wi := textinput.New()
	wi.Placeholder = "/path/to/dir"
	wi.Width = 50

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
		}
	}
	return m, nil
}

// ── Event handling ────────────────────────────────────────────────────────────

func (m Model) handleEvent(evt daemon.Evt) (tea.Model, tea.Cmd) {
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

	case daemon.EvtTaskUpdate:
		if evt.Task != nil {
			m.upsertTask(evt.Task)
			if evt.PoolSize > 0 {
				m.poolSize = evt.PoolSize
			}
		}

	case daemon.EvtHostStatus:
		for id, status := range evt.HostStatus {
			m.hostStatus[id] = status
		}
		// Update install overlay if we're watching this host.
		if evt.Msg != "" {
			for _, h := range m.hosts {
				if h.ID == evt.HostID {
					if m.mode == modeInstalling && m.installHostAlias == h.Alias {
						m.installMsg = evt.Msg
					}
					break
				}
			}
		}
		// Auto-close installing overlay when connected.
		if st := evt.HostStatus[evt.HostID]; st == daemon.HostConnected && m.mode == modeInstalling {
			m.mode = modeNormal
		}

	case daemon.EvtLogLine:
		id := evt.TaskID
		prefix := "[" + evt.Stream + "] "
		m.logLines[id] = append(m.logLines[id], prefix+evt.Line)
		if len(m.logLines[id]) > 500 {
			m.logLines[id] = m.logLines[id][len(m.logLines[id])-500:]
		}
	}

	return m, WaitForEvent(m.scanner)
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
		}
	case key.Matches(msg, keys.Down):
		if m.cursor < len(m.tasks)-1 {
			m.cursor++
		}
	case key.Matches(msg, keys.MoveUp):
		if m.cursor > 0 && len(m.tasks) > 0 {
			_ = m.client.Send(daemon.Cmd{Type: daemon.CmdMoveUp, ID: m.tasks[m.cursor].ID})
			m.cursor--
		}
	case key.Matches(msg, keys.MoveDown):
		if m.cursor < len(m.tasks)-1 {
			_ = m.client.Send(daemon.Cmd{Type: daemon.CmdMoveDown, ID: m.tasks[m.cursor].ID})
			m.cursor++
		}
	case key.Matches(msg, keys.Menu):
		return m.openMenuModal()
	default:
		for _, uc := range m.normalCmds() {
			if !uc.isSep() && uc.Key == k {
				if uc.Exec != nil {
					c := uc.Exec(&m)
					return m, c
				}
				break
			}
		}
	}
	return m, nil
}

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
					return m.enterWarn([]Warning{{warnCatWorkDir, dir + " does not exist"}}, sendCmd)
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
		m.cmdInput.Placeholder = "command…"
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
		m.cmdInput.Placeholder = "command…"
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

// ── Dependency editor mode ────────────────────────────────────────────────────

func (m *Model) depEditorList() []*store.Task {
	var list []*store.Task
	for _, t := range m.tasks {
		if t.ID != m.depTaskID {
			list = append(list, t)
		}
	}
	return list
}

func (m Model) updateDep(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	list := m.depEditorList()

	switch {
	case key.Matches(msg, keys.Escape):
		m.saveDeps()
		m.mode = modeNormal

	case key.Matches(msg, keys.Up):
		if m.depCursor > 0 {
			m.depCursor--
		}

	case key.Matches(msg, keys.Down):
		if m.depCursor < len(list)-1 {
			m.depCursor++
		}

	case key.Matches(msg, keys.Confirm):
		if m.depCursor < len(list) {
			m.toggleDep(list[m.depCursor].ID)
		}

	default:
		if msg.String() == " " && m.depCursor < len(list) {
			m.toggleDep(list[m.depCursor].ID)
		}
	}
	return m, nil
}

func (m *Model) toggleDep(depID string) {
	for i, d := range m.depSelected {
		if d == depID {
			m.depSelected = append(m.depSelected[:i], m.depSelected[i+1:]...)
			return
		}
	}
	if !m.wouldCreateCycle(m.depTaskID, depID) {
		m.depSelected = append(m.depSelected, depID)
	}
}

func (m *Model) wouldCreateCycle(editingID, candidateID string) bool {
	visited := map[string]bool{}
	var reach func(id string) bool
	reach = func(id string) bool {
		if id == editingID {
			return true
		}
		if visited[id] {
			return false
		}
		visited[id] = true
		for _, t := range m.tasks {
			if t.ID == id {
				for _, dep := range t.DependsOn {
					if reach(dep) {
						return true
					}
				}
			}
		}
		return false
	}
	return reach(candidateID)
}

func (m *Model) saveDeps() {
	_ = m.client.Send(daemon.Cmd{
		Type: daemon.CmdSetDeps,
		ID:   m.depTaskID,
		Deps: m.depSelected,
	})
}

// ── Helpers ───────────────────────────────────────────────────────────────────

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

func (m *Model) hasDep(depID string) bool {
	for _, d := range m.depSelected {
		if d == depID {
			return true
		}
	}
	return false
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
		if uc.isSep() {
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
				c := uc.Exec(m)
				// If Exec didn't change the mode (e.g. it just sent a command),
				// return to normal so the menu closes.
				if m.mode == modeChoice {
					m.mode = modeNormal
				}
				return c
			},
		})
	}

	title := "shellscheduler"
	if len(m.tasks) > 0 {
		t := m.tasks[m.cursor]
		title = "#" + m.taskNum(t.ID) + " " + t.DisplayName()
	}
	m.choiceTitle = title
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceOnEsc = nil
	m.choiceItems = items
	m.choiceCursor = firstSelectable(items)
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

	m.choiceTitle = "Edit #" + m.taskNum(taskID) + ": " + t.DisplayName()
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceCursor = 0

	items := []choiceItem{
		{
			Key:   "e",
			Label: "edit command",
			onSelect: func(m *Model) tea.Cmd {
				m.cmdEditID = taskID
				m.cmdInput.SetValue(taskCmd)
				m.cmdInput.CursorEnd()
				m.cmdInput.Placeholder = "command…"
				m.mode = modeEditCmd
				return m.cmdInput.Focus()
			},
		},
		{
			Key:   "w",
			Label: "working directory",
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
			Label: "dependencies",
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
			Label: "run on host  (now: " + currentHost + ")",
			onSelect: func(m *Model) tea.Cmd {
				m.setupChangeHostPicker(taskID)
				return nil
			},
		})
	}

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

	m.choiceTitle = "Delete #" + m.taskNum(taskID) + ": " + t.DisplayName() + "?"
	m.choiceInfo = nil
	m.choiceDanger = false
	if len(dependents) > 0 {
		m.choiceInfo = append([]string{"Will block these dependents:"}, dependents...)
		m.choiceDanger = true
	}
	m.choiceCursor = 0
	m.choiceItems = []choiceItem{
		{
			Key:    "y",
			Label:  "yes, delete",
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
			Label: "cancel",
			onSelect: func(m *Model) tea.Cmd {
				m.mode = modeNormal
				return nil
			},
		},
	}
	m.mode = modeChoice
}


// ── Template helpers ──────────────────────────────────────────────────────────

const tmplNameW = 16 // name column width in template table views

// setupTemplatePicker configures the choice modal to list templates as a table.
func (m *Model) setupTemplatePicker() {
	cmdW := 41 - tmplNameW - 2 // labelW(41) - nameW - "  "(2)

	items := make([]choiceItem, 0, len(m.templates)+3)

	if len(m.templates) > 0 {
		items = append(items, hdr(fmt.Sprintf("%-*s  %s", tmplNameW, "NAME", "COMMAND")))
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
		Label: "manage templates…",
		onSelect: func(m *Model) tea.Cmd {
			m.choiceOnEsc = func(m *Model) tea.Cmd {
				m.setupTemplatePicker()
				return nil
			}
			m.setupTemplateManager()
			return nil
		},
	})
	m.choiceTitle = "Use template"
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceOnEsc = nil
	m.choiceItems = items
	m.choiceCursor = firstSelectable(items)
	m.mode = modeChoice
}


// setupTemplateManager shows all templates as a table; selecting one opens its action sub-menu.
func (m *Model) setupTemplateManager() {
	cmdW := 41 - tmplNameW - 2

	items := make([]choiceItem, 0, len(m.templates)+4)

	if len(m.templates) > 0 {
		items = append(items, hdr(fmt.Sprintf("%-*s  %s", tmplNameW, "NAME", "COMMAND")))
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
		Label: "close",
		onSelect: func(m *Model) tea.Cmd {
			m.choiceOnEsc = nil
			m.mode = modeNormal
			return nil
		},
	})
	m.choiceTitle = fmt.Sprintf("Manage templates (%d)", len(m.templates))
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceOnEsc = nil // ESC from manager → normal
	m.choiceItems = items
	m.choiceCursor = firstSelectable(items)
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
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceCursor = 0
	m.choiceItems = []choiceItem{
		{
			Key:   "n",
			Label: "rename…",
			onSelect: func(m *Model) tea.Cmd {
				cp := *t
				m.pendingTemplate = &cp
				m.cmdInput.SetValue(t.Name)
				m.cmdInput.CursorEnd()
				m.cmdInput.Placeholder = "template name…"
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
			Label: "edit command…",
			onSelect: func(m *Model) tea.Cmd {
				cp := *t
				m.pendingTemplate = &cp
				m.cmdInput.SetValue(t.Command)
				m.cmdInput.CursorEnd()
				m.cmdInput.Placeholder = "command…"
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
			Label:  "delete",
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
			Label: "← back to list",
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
	m.cmdInput.Placeholder = "template name…"
	m.mode = modeTemplateName
	return m.cmdInput.Focus()
}

// ── Warn mode ─────────────────────────────────────────────────────────────────

func (m Model) enterWarn(warns []Warning, cmds ...daemon.Cmd) (tea.Model, tea.Cmd) {
	lines := make([]string, len(warns))
	for i, w := range warns {
		lines[i] = w.String()
	}
	m.warnLines = lines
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
		m.warnLines = nil
		m.warnCmds = nil
		m.mode = modeNormal
	case key.Matches(msg, keys.Escape):
		m.warnLines = nil
		m.warnCmds = nil
		m.mode = modeNormal
	}
	return m, nil
}

// copyLogToClipboard pipes the current task's log lines to wl-copy.
func (m *Model) copyLogToClipboard() {
	lines := m.currentLogLines()
	if len(lines) == 0 {
		return
	}
	cmd := exec.Command("wl-copy")
	cmd.Stdin = strings.NewReader(strings.Join(lines, "\n"))
	_ = cmd.Run()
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

// hostAlias returns the display alias for a hostID (or "local" for empty).
func (m Model) hostAlias(hostID string) string {
	if hostID == "" {
		return "local"
	}
	for _, h := range m.hosts {
		if h.ID == hostID {
			return h.Alias
		}
	}
	return hostID
}

// ── Host add modes ────────────────────────────────────────────────────────────

func (m Model) updateHostAlias(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Confirm):
		alias := strings.TrimSpace(m.cmdInput.Value())
		if alias == "" {
			m.mode = modeNormal
			m.cmdInput.Blur()
			return m, nil
		}
		m.pendingHost.Alias = alias
		m.cmdInput.SetValue("")
		m.cmdInput.Placeholder = "user@host  (e.g. pi@192.168.1.100)"
		m.mode = modeHostSSHAddr
		return m, m.cmdInput.Focus()
	case key.Matches(msg, keys.Escape):
		m.pendingHost = nil
		m.mode = modeNormal
		m.cmdInput.Blur()
		return m, nil
	}
	var cmd tea.Cmd
	m.cmdInput, cmd = m.cmdInput.Update(msg)
	return m, cmd
}

func (m Model) updateHostSSHAddr(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Confirm):
		addr := strings.TrimSpace(m.cmdInput.Value())
		m.cmdInput.Blur()
		m.cmdInput.Placeholder = "command…"
		if addr == "" || m.pendingHost == nil {
			m.pendingHost = nil
			m.mode = modeNormal
			return m, nil
		}
		m.pendingHost.SSHAddr = addr
		h := m.pendingHost
		m.pendingHost = nil
		m.mode = modeNormal
		_ = m.client.Send(daemon.Cmd{Type: daemon.CmdAddHost, Host: h})
		return m, nil
	case key.Matches(msg, keys.Escape):
		m.pendingHost = nil
		m.mode = modeNormal
		m.cmdInput.Blur()
		m.cmdInput.Placeholder = "command…"
		return m, nil
	}
	var cmd tea.Cmd
	m.cmdInput, cmd = m.cmdInput.Update(msg)
	return m, cmd
}

// ── Host picker (used after add and in edit modal) ────────────────────────────

// setupAddHostPicker shows a picker to choose where the pending task runs.
// All onSelect closures use the *Model parameter (current Bubbletea state),
// not the receiver — this avoids stale-pointer issues with value-copied models.
func (m *Model) setupAddHostPicker() {
	items := make([]choiceItem, 0, len(m.hosts)+2)

	// Local is always available.
	items = append(items, choiceItem{
		Key:   "l",
		Label: "local",
		onSelect: func(m *Model) tea.Cmd {
			task := m.pendingAddTask
			m.pendingAddTask = nil
			m.mode = modeNormal
			if task != nil {
				_ = m.client.Send(daemon.Cmd{Type: daemon.CmdAddTask, Task: task})
			}
			return nil
		},
	})

	for i, h := range m.hosts {
		hostID := h.ID
		st := m.hostStatus[h.ID]
		dot := "○"
		if st == daemon.HostConnected {
			dot = "●"
		} else if st == daemon.HostInstalling || st == daemon.HostConnecting {
			dot = "◌"
		}
		label := dot + " " + h.Alias
		if h.SSHAddr != "" {
			label += "  (" + h.SSHAddr + ")"
		}
		items = append(items, choiceItem{
			Key:   fmt.Sprintf("%d", (i+1)%10),
			Label: label,
			onSelect: func(m *Model) tea.Cmd {
				task := m.pendingAddTask
				m.pendingAddTask = nil
				m.mode = modeNormal
				if task != nil {
					task.HostID = hostID
					task.WorkDir = "" // remote daemon uses its own CWD
					_ = m.client.Send(daemon.Cmd{Type: daemon.CmdAddTask, Task: task, HostID: hostID})
				}
				return nil
			},
		})
	}

	cmdLabel := ""
	if m.pendingAddTask != nil {
		cmdLabel = layout.Truncate(m.pendingAddTask.Command, 40)
	}
	m.choiceTitle = "Run on — " + cmdLabel
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceOnEsc = func(m *Model) tea.Cmd {
		m.pendingAddTask = nil
		m.mode = modeAdd
		return m.cmdInput.Focus()
	}
	m.choiceItems = items
	m.choiceCursor = firstSelectable(items)
	m.mode = modeChoice
}

// setupChangeHostPicker opens a picker to change the host of an existing DRAFT task.
func (m *Model) setupChangeHostPicker(taskID string) {
	items := make([]choiceItem, 0, len(m.hosts)+2)

	change := func(hostID string) tea.Cmd {
		return func() tea.Msg {
			_ = m.client.Send(daemon.Cmd{Type: daemon.CmdSetHost, ID: taskID, HostID: hostID})
			return nil
		}
	}

	items = append(items, choiceItem{
		Key:   "l",
		Label: "local",
		onSelect: func(m *Model) tea.Cmd {
			m.mode = modeNormal
			return change("")
		},
	})

	for i, h := range m.hosts {
		host := h
		st := m.hostStatus[h.ID]
		dot := "○"
		if st == daemon.HostConnected {
			dot = "●"
		} else if st == daemon.HostInstalling || st == daemon.HostConnecting {
			dot = "◌"
		}
		items = append(items, choiceItem{
			Key:   fmt.Sprintf("%d", (i+1)%10),
			Label: dot + " " + host.Alias + "  (" + host.SSHAddr + ")",
			onSelect: func(m *Model) tea.Cmd {
				m.mode = modeNormal
				return change(host.ID)
			},
		})
	}

	m.choiceTitle = "Change host"
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceOnEsc = func(m *Model) tea.Cmd {
		m.setupEditModal()
		return nil
	}
	m.choiceItems = items
	m.choiceCursor = firstSelectable(items)
	m.mode = modeChoice
}

// ── Host Manager ──────────────────────────────────────────────────────────────

func (m *Model) setupHostManager() {
	items := make([]choiceItem, 0, len(m.hosts)+4)

	if len(m.hosts) > 0 {
		items = append(items, hdr(fmt.Sprintf("%-12s  %-22s  %s", "ALIAS", "SSH ADDRESS", "STATUS")))
	}

	for i, h := range m.hosts {
		host := h
		status := m.hostStatus[h.ID]
		if status == "" {
			status = "unknown"
		}
		aliasField := layout.Truncate(h.Alias, 12)
		addrField := layout.Truncate(h.SSHAddr, 22)
		items = append(items, choiceItem{
			Key:   fmt.Sprintf("%d", (i+1)%10),
			Label: fmt.Sprintf("%-12s  %-22s  %s", aliasField, addrField, status),
			onSelect: func(m *Model) tea.Cmd {
				m.setupHostActions(host)
				return nil
			},
		})
	}

	items = append(items, sep())
	items = append(items, choiceItem{
		Key:   "a",
		Label: "add new host…",
		onSelect: func(m *Model) tea.Cmd {
			m.pendingHost = &store.Host{
				ID:         newHostID(),
				DaemonPort: 8787,
				Token:      newHostID() + newHostID(),
			}
			m.cmdInput.SetValue("")
			m.cmdInput.Placeholder = "alias  (e.g. server1, home-nas)"
			m.mode = modeHostAlias
			return m.cmdInput.Focus()
		},
	})
	items = append(items, choiceItem{
		Key:   "q",
		Label: "close",
		onSelect: func(m *Model) tea.Cmd {
			m.mode = modeNormal
			return nil
		},
	})

	m.choiceTitle = fmt.Sprintf("Remote Hosts (%d)", len(m.hosts))
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceOnEsc = nil
	m.choiceItems = items
	m.choiceCursor = firstSelectable(items)
	m.mode = modeChoice
}

func (m *Model) setupHostActions(h *store.Host) {
	status := m.hostStatus[h.ID]
	m.choiceOnEsc = func(m *Model) tea.Cmd {
		m.setupHostManager()
		return nil
	}
	m.choiceTitle = h.Alias + "  (" + h.SSHAddr + ")"
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceCursor = 0

	items := []choiceItem{}

	if status == daemon.HostOffline || status == "" || status == "unknown" {
		items = append(items, choiceItem{
			Key:   "i",
			Label: "install daemon via SSH…",
			onSelect: func(m *Model) tea.Cmd {
				m.installHostAlias = h.Alias
				m.installMsg = "starting…"
				m.mode = modeInstalling
				_ = m.client.Send(daemon.Cmd{Type: daemon.CmdInstallHost, ID: h.ID})
				return nil
			},
		})
		items = append(items, choiceItem{
			Key:   "r",
			Label: "retry connection",
			onSelect: func(m *Model) tea.Cmd {
				_ = m.client.Send(daemon.Cmd{Type: daemon.CmdInstallHost, ID: h.ID})
				m.mode = modeNormal
				return nil
			},
		})
	}

	items = append(items, choiceItem{
		Key:    "d",
		Label:  "remove host",
		Danger: true,
		onSelect: func(m *Model) tea.Cmd {
			_ = m.client.Send(daemon.Cmd{Type: daemon.CmdRemoveHost, ID: h.ID})
			for i, hh := range m.hosts {
				if hh.ID == h.ID {
					m.hosts = append(m.hosts[:i], m.hosts[i+1:]...)
					break
				}
			}
			m.setupHostManager()
			return nil
		},
	})
	items = append(items, sep())
	items = append(items, choiceItem{
		Key:   "q",
		Label: "← back to list",
		onSelect: func(m *Model) tea.Cmd {
			m.setupHostManager()
			return nil
		},
	})

	m.choiceItems = items
	m.mode = modeChoice
}

// newHostID generates a random 8-char identifier for a new host or token.
func newHostID() string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 8)
	for i := range b {
		b[i] = chars[rand.Intn(len(chars))]
	}
	return string(b)
}

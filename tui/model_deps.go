package tui

import (
	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/ZeroCode0c/moonshell/daemon"
	"github.com/ZeroCode0c/moonshell/store"
)

// ── Dependency editor mode ────────────────────────────────────────────────────

// depEntry is one row in the dependency editor.
// task is nil for orphaned deps (the referenced task no longer exists).
type depEntry struct {
	task *store.Task
	id   string
}

func (m *Model) depEditorList() []depEntry {
	known := make(map[string]*store.Task, len(m.tasks))
	for _, t := range m.tasks {
		known[t.ID] = t
	}

	var list []depEntry

	// Orphaned deps first — they're the broken ones that need attention.
	for _, depID := range m.depSelected {
		if _, ok := known[depID]; !ok {
			list = append(list, depEntry{task: nil, id: depID})
		}
	}

	// Existing tasks, excluding the task being edited.
	for _, t := range m.tasks {
		if t.ID != m.depTaskID {
			list = append(list, depEntry{task: t, id: t.ID})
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
			m.toggleDep(list[m.depCursor].id)
		}

	default:
		if msg.String() == " " && m.depCursor < len(list) {
			m.toggleDep(list[m.depCursor].id)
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

func (m *Model) hasDep(depID string) bool {
	for _, d := range m.depSelected {
		if d == depID {
			return true
		}
	}
	return false
}

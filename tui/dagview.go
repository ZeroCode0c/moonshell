package tui

import (
	"fmt"
	"strings"

	"github.com/ZeroCode0c/moonshell/i18n"
	"github.com/ZeroCode0c/moonshell/store"
	"github.com/ZeroCode0c/moonshell/tuikit/layout"
)

func (m Model) renderDAG() string {
	if len(m.tasks) == 0 {
		return layout.Box([]string{"  " + i18n.T("dag.empty")}, 20, sDim, sBorder)
	}

	// Build id → task map and find roots (no dependencies).
	byID := make(map[string]*store.Task, len(m.tasks))
	for _, t := range m.tasks {
		byID[t.ID] = t
	}

	// Group tasks into connected components (forests).
	visited := make(map[string]bool)
	var components [][]string

	var collectTree func(id string) []string
	collectTree = func(id string) []string {
		if visited[id] {
			return nil
		}
		visited[id] = true
		chain := []string{id}
		// Find tasks that depend on this one.
		for _, t := range m.tasks {
			for _, dep := range t.DependsOn {
				if dep == id {
					chain = append(chain, collectTree(t.ID)...)
				}
			}
		}
		return chain
	}

	for _, t := range m.tasks {
		if !visited[t.ID] {
			component := collectTree(t.ID)
			if len(component) > 0 {
				components = append(components, component)
			}
		}
	}

	maxW := m.width - 4
	var lines []string
	lines = append(lines, sColHdr.Render(layout.PadRight("  "+i18n.T("dag.title"), maxW)))
	lines = append(lines, layout.HRule(maxW, sSep))

	for ci, comp := range components {
		// Render each component as a simple horizontal chain or tree.
		compLines := renderComponent(comp, byID, maxW-2)
		lines = append(lines, compLines...)
		if ci < len(components)-1 {
			lines = append(lines, sDim.Render(strings.Repeat("╌", maxW)))
		}
	}

	lines = append(lines, layout.HRule(maxW, sSep))
	lines = append(lines, sDim.Render(layout.PadRight("  "+i18n.T("dag.legend"), maxW)))

	return layout.Box(lines, maxW+2, sDim, sBorder)
}

func renderComponent(ids []string, byID map[string]*store.Task, maxW int) []string {
	if len(ids) == 0 {
		return nil
	}

	// Build levels via topological sort within component.
	levels := topoLevels(ids, byID)

	var lines []string
	for _, level := range levels {
		var parts []string
		for _, id := range level {
			t := byID[id]
			if t == nil {
				continue
			}
			node := fmt.Sprintf("[%s %s]", dagSymbol(t.Status), layout.Truncate(t.DisplayName(), 18))
			parts = append(parts, statusStyleFor(t.Status).Render(node))
		}
		line := "  " + strings.Join(parts, sDim.Render(" ──→ "))
		lines = append(lines, layout.Truncate(line, maxW))
	}
	return lines
}

func dagSymbol(s store.Status) string {
	switch s {
	case store.StatusDone:
		return "✓"
	case store.StatusRunning:
		return "▶"
	case store.StatusPaused:
		return "⏸"
	case store.StatusBlocked:
		return "░"
	case store.StatusDraft:
		return "·"
	case store.StatusFailed:
		return "✗"
	case store.StatusSkipped:
		return "⊘"
	case store.StatusCancelled:
		return "✕"
	}
	return "·"
}

// topoLevels groups IDs into layers for left-to-right rendering.
func topoLevels(ids []string, byID map[string]*store.Task) [][]string {
	inSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		inSet[id] = true
	}

	level := make(map[string]int, len(ids))
	var assignLevel func(id string) int
	assignLevel = func(id string) int {
		if l, ok := level[id]; ok {
			return l
		}
		t := byID[id]
		if t == nil {
			level[id] = 0
			return 0
		}
		max := -1
		for _, dep := range t.DependsOn {
			if inSet[dep] {
				if l := assignLevel(dep); l > max {
					max = l
				}
			}
		}
		level[id] = max + 1
		return max + 1
	}

	maxLevel := 0
	for _, id := range ids {
		if l := assignLevel(id); l > maxLevel {
			maxLevel = l
		}
	}

	layers := make([][]string, maxLevel+1)
	for _, id := range ids {
		l := level[id]
		layers[l] = append(layers[l], id)
	}
	return layers
}

// Package commands provides a generic, typed command registry for Bubbletea
// TUI applications.
//
// The core idea: declare all actions available in a given interaction mode as
// a single [Set], then reuse that Set for both keyboard dispatch and menu
// rendering — no divergence between what keys do and what the menu shows.
//
// Typical usage:
//
//	type MyModel struct { ... }
//
//	func (m *MyModel) normalCmds() commands.Set[MyModel] {
//	    return commands.Set[MyModel]{
//	        {Key: "a", Label: "add task", Exec: func(m *MyModel) tea.Cmd { ... }},
//	        commands.Sep[MyModel](),
//	        {Key: "q", Label: "quit", Exec: func(m *MyModel) tea.Cmd { return tea.Quit }},
//	    }
//	}
//
//	// In Update:
//	if tc, ok := m.normalCmds().Dispatch(msg.String(), &m); ok {
//	    return m, tc
//	}
//
//	// In a menu view:
//	items := m.normalCmds().ToItems()  // → []modal.Item ready for modal.Render
package commands

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/ZeroCode0c/moonshell/tuikit/modal"
)

// Cmd is a single user-visible action.
// M is the application model type (typically the Bubbletea model struct).
//
// A Cmd with an empty Key and nil Exec is treated as a visual separator by
// [Set.ToItems] and [Set.Dispatch].
type Cmd[M any] struct {
	Key    string
	Label  string
	Danger bool
	Exec   func(m *M) tea.Cmd // nil on separators
}

// IsSep reports whether this entry is a visual separator (no key, no handler).
func (c Cmd[M]) IsSep() bool { return c.Key == "" && c.Exec == nil }

// Sep returns a visual separator placeholder for use inside a [Set] literal.
func Sep[M any]() Cmd[M] { return Cmd[M]{} }

// Set is an ordered slice of [Cmd] — the single source of truth for the
// actions available in one interaction mode.  Separators (created with [Sep])
// are included so that rendering and dispatch share the same list.
type Set[M any] []Cmd[M]

// Find returns the first non-separator command whose Key equals key,
// and true.  Returns a zero Cmd and false if none matched.
func (s Set[M]) Find(key string) (Cmd[M], bool) {
	for _, c := range s {
		if !c.IsSep() && c.Key == key {
			return c, true
		}
	}
	return Cmd[M]{}, false
}

// Dispatch finds the command for key, calls its Exec handler against m, and
// returns the resulting [tea.Cmd] and true.
// Returns nil, false if no command matched; returns nil, true if the matched
// command has a nil Exec (e.g. a separator or a display-only entry).
func (s Set[M]) Dispatch(key string, m *M) (tea.Cmd, bool) {
	c, ok := s.Find(key)
	if !ok {
		return nil, false
	}
	if c.Exec == nil {
		return nil, true
	}
	return c.Exec(m), true
}

// ToItems converts the Set into [modal.Item] values ready for [modal.Render].
// Exec callbacks are not included — the caller wires interactivity separately.
// Separators become modal separator items; all other entries carry Key, Label,
// and Danger as-is.
func (s Set[M]) ToItems() []modal.Item {
	items := make([]modal.Item, len(s))
	for i, c := range s {
		items[i] = modal.Item{
			Key:    c.Key,
			Label:  c.Label,
			Danger: c.Danger,
			Sep:    c.IsSep(),
		}
	}
	return items
}

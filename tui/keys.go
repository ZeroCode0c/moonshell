package tui

import "github.com/charmbracelet/bubbles/key"

type keyMap struct {
	Up       key.Binding
	Down     key.Binding
	MoveUp   key.Binding
	MoveDown key.Binding
	Add      key.Binding
	AddDep   key.Binding
	Commit   key.Binding
	CommitAll key.Binding
	Delete   key.Binding
	Pause    key.Binding
	Cancel   key.Binding
	Reset    key.Binding
	Pool     key.Binding
	Log      key.Binding
	DAG      key.Binding
	Error    key.Binding
	Menu     key.Binding
	Quit     key.Binding
	QuitAll  key.Binding
	Edit     key.Binding
	WorkDir  key.Binding
	Copy     key.Binding
	Template  key.Binding
	SaveTmpl  key.Binding
	Duplicate key.Binding
	Confirm   key.Binding
	Escape    key.Binding
}

var keys = keyMap{
	Up: key.NewBinding(
		key.WithKeys("up", "k"),
		key.WithHelp("↑/k", "up"),
	),
	Down: key.NewBinding(
		key.WithKeys("down", "j"),
		key.WithHelp("↓/j", "down"),
	),
	MoveUp: key.NewBinding(
		key.WithKeys("K"),
		key.WithHelp("K", "move up"),
	),
	MoveDown: key.NewBinding(
		key.WithKeys("J"),
		key.WithHelp("J", "move down"),
	),
	Add: key.NewBinding(
		key.WithKeys("a"),
		key.WithHelp("a", "add task"),
	),
	AddDep: key.NewBinding(
		key.WithKeys("A"),
		key.WithHelp("A", "add dependent"),
	),
	Commit: key.NewBinding(
		key.WithKeys("r"),
		key.WithHelp("r", "run/commit"),
	),
	CommitAll: key.NewBinding(
		key.WithKeys("R"),
		key.WithHelp("R", "run all drafts"),
	),
	Delete: key.NewBinding(
		key.WithKeys("d", "delete"),
		key.WithHelp("d", "remove"),
	),
	Pause: key.NewBinding(
		key.WithKeys("p"),
		key.WithHelp("p", "pause/resume"),
	),
	Cancel: key.NewBinding(
		key.WithKeys("x"),
		key.WithHelp("x", "cancel (keep)"),
	),
	Reset: key.NewBinding(
		key.WithKeys("b"),
		key.WithHelp("b", "reset to draft"),
	),
	Pool: key.NewBinding(
		key.WithKeys("P"),
		key.WithHelp("P", "pool size"),
	),
	Log: key.NewBinding(
		key.WithKeys("l"),
		key.WithHelp("l", "toggle log"),
	),
	DAG: key.NewBinding(
		key.WithKeys("g"),
		key.WithHelp("g", "dag view"),
	),
	Error: key.NewBinding(
		key.WithKeys("e"),
		key.WithHelp("e", "view error"),
	),
	Menu: key.NewBinding(
		key.WithKeys("?"),
		key.WithHelp("?", "menu"),
	),
	Quit: key.NewBinding(
		key.WithKeys("q"),
		key.WithHelp("q", "quit"),
	),
	QuitAll: key.NewBinding(
		key.WithKeys("Q"),
		key.WithHelp("Q", "quit+stop daemon"),
	),
	Edit: key.NewBinding(
		key.WithKeys("m"),
		key.WithHelp("m", "edit task"),
	),
	WorkDir: key.NewBinding(
		key.WithKeys("w"),
		key.WithHelp("w", "set working dir"),
	),
	Copy: key.NewBinding(
		key.WithKeys("c"),
		key.WithHelp("c", "copy log"),
	),
	Template: key.NewBinding(
		key.WithKeys("t"),
		key.WithHelp("t", "use template"),
	),
	SaveTmpl: key.NewBinding(
		key.WithKeys("T"),
		key.WithHelp("T", "save as template"),
	),
	Duplicate: key.NewBinding(
		key.WithKeys("y"),
		key.WithHelp("y", "duplicate task"),
	),
	Confirm: key.NewBinding(
		key.WithKeys("enter"),
		key.WithHelp("↵", "confirm"),
	),
	Escape: key.NewBinding(
		key.WithKeys("esc"),
		key.WithHelp("esc", "cancel/back"),
	),
}

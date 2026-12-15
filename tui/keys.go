package tui

import "github.com/charmbracelet/bubbles/key"

// keyMap holds the keybindings for core navigation and modal chrome — the
// keys used across every mode. Everything else (add/commit/pause/delete/...)
// is driven by tui/commands.go's normalCmds(), the single source of truth
// for normal-mode actions; there is deliberately no key.Binding for those,
// so editing one here would silently do nothing for them.
type keyMap struct {
	Up            key.Binding
	Down          key.Binding
	MoveUp        key.Binding
	MoveDown      key.Binding
	Menu          key.Binding
	Quit          key.Binding
	Confirm       key.Binding
	Escape        key.Binding
	LogScrollUp   key.Binding
	LogScrollDown key.Binding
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
	Menu: key.NewBinding(
		key.WithKeys("?"),
		key.WithHelp("?", "menu"),
	),
	Quit: key.NewBinding(
		key.WithKeys("q"),
		key.WithHelp("q", "quit"),
	),
	Confirm: key.NewBinding(
		key.WithKeys("enter"),
		key.WithHelp("↵", "confirm"),
	),
	Escape: key.NewBinding(
		key.WithKeys("esc"),
		key.WithHelp("esc", "cancel/back"),
	),
	LogScrollUp: key.NewBinding(
		key.WithKeys("<"),
		key.WithHelp("<", "log scroll up"),
	),
	LogScrollDown: key.NewBinding(
		key.WithKeys(">"),
		key.WithHelp(">", "log scroll down"),
	),
}

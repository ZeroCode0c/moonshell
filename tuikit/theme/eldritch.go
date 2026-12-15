// Package theme provides the Eldritch dark colour scheme as a reusable Theme
// struct that can be consumed by tuikit/modal, tuikit/widget, and any other
// package that needs consistent styling.
package theme

import "github.com/charmbracelet/lipgloss"

// Theme holds every display style used by a moonshell-compatible TUI.
type Theme struct {
	Header   lipgloss.Style
	Sep      lipgloss.Style
	ColHdr   lipgloss.Style
	Cursor   lipgloss.Style
	Selected lipgloss.Style
	Dim      lipgloss.Style
	Prompt   lipgloss.Style
	Error    lipgloss.Style
	BarFill  lipgloss.Style
	BarEmpty lipgloss.Style
	Border   lipgloss.Style
	Key      lipgloss.Style
	Normal   lipgloss.Style
	Debug    DebugTheme
}

// DebugTheme holds styles for the full-screen debug log view.
type DebugTheme struct {
	Err  lipgloss.Style
	Warn lipgloss.Style
	Inf  lipgloss.Style
	Ts   lipgloss.Style
	Msg  lipgloss.Style
	Cont lipgloss.Style
}

// Eldritch returns the Eldritch dark theme.
//
// Palette reference (all hex):
//
//	#a48cf4  purple accent   – headers, filled bar
//	#3b3d57  dark muted      – separators, empty bar, border
//	#565f89  medium muted    – column headers, dim text
//	#ff9e64  orange          – cursor, log errors, log-err lines
//	#2a2b3d  dark bg         – selected-row background
//	#7aa2f7  blue            – prompts
//	#f7768e  red-pink        – errors
//	#e0af68  amber           – key hints, warn
//	#cdd6f4  light fg        – normal text, log stdout
//	#9ece6a  green           – running status (used in tui/, not stored here)
//	#a9b1d6  pale fg         – queued status, debug info messages
func Eldritch() Theme {
	return Theme{
		Header:   lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#a48cf4")),
		Sep:      lipgloss.NewStyle().Foreground(lipgloss.Color("#3b3d57")),
		ColHdr:   lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89")).Bold(true),
		Cursor:   lipgloss.NewStyle().Foreground(lipgloss.Color("#ff9e64")).Bold(true),
		Selected: lipgloss.NewStyle().Background(lipgloss.Color("#2a2b3d")),
		Dim:      lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89")),
		Prompt:   lipgloss.NewStyle().Foreground(lipgloss.Color("#7aa2f7")).Bold(true),
		Error:    lipgloss.NewStyle().Foreground(lipgloss.Color("#f7768e")),
		BarFill:  lipgloss.NewStyle().Foreground(lipgloss.Color("#a48cf4")),
		BarEmpty: lipgloss.NewStyle().Foreground(lipgloss.Color("#3b3d57")),
		Border:   lipgloss.NewStyle().Foreground(lipgloss.Color("#3b3d57")),
		Key:      lipgloss.NewStyle().Foreground(lipgloss.Color("#e0af68")),
		Normal:   lipgloss.NewStyle().Foreground(lipgloss.Color("#cdd6f4")),
		Debug: DebugTheme{
			Err:  lipgloss.NewStyle().Foreground(lipgloss.Color("#f7768e")).Bold(true),
			Warn: lipgloss.NewStyle().Foreground(lipgloss.Color("#e0af68")).Bold(true),
			Inf:  lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89")),
			Ts:   lipgloss.NewStyle().Foreground(lipgloss.Color("#3b3d57")),
			Msg:  lipgloss.NewStyle().Foreground(lipgloss.Color("#a9b1d6")),
			Cont: lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89")),
		},
	}
}

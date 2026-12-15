package tui

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/ZeroCode0c/moonshell/i18n"
	"github.com/ZeroCode0c/moonshell/store"
	"github.com/ZeroCode0c/moonshell/tuikit/layout"
	"github.com/ZeroCode0c/moonshell/tuikit/theme"
)

// ── Eldritch dark theme ───────────────────────────────────────────────────────
//
// Theme setup and the top-level View() dispatcher live here. Everything View()
// delegates to is split by concern: view_table.go (main task table),
// view_log.go (split log pane), view_modals.go (dep editor / choice / warn /
// error / installing / sudo overlays), view_debug.go (disconnected + debug
// log full-screen views).

var _th = theme.Eldritch()

var (
	sHeader   = _th.Header
	sSep      = _th.Sep
	sColHdr   = _th.ColHdr
	sCursor   = _th.Cursor
	sSelected = _th.Selected
	sDim      = _th.Dim
	sPrompt   = _th.Prompt
	sError    = _th.Error
	sBarFill  = _th.BarFill
	sBarEmpty = _th.BarEmpty
	sBorder   = _th.Border
	sKey      = _th.Key

	sDebugErr  = _th.Debug.Err
	sDebugWarn = _th.Debug.Warn
	sDebugInf  = _th.Debug.Inf
	sDebugTs   = _th.Debug.Ts
	sDebugMsg  = _th.Debug.Msg
	sDebugCont = _th.Debug.Cont

	statusStyle = map[store.Status]lipgloss.Style{
		store.StatusDraft:       lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89")).Italic(true),
		store.StatusBlocked:     lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89")),
		store.StatusQueued:      lipgloss.NewStyle().Foreground(lipgloss.Color("#a9b1d6")),
		store.StatusRunning:     lipgloss.NewStyle().Foreground(lipgloss.Color("#9ece6a")),
		store.StatusPaused:      lipgloss.NewStyle().Foreground(lipgloss.Color("#e0af68")),
		store.StatusDone:        lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89")),
		store.StatusFailed:      lipgloss.NewStyle().Foreground(lipgloss.Color("#f7768e")),
		store.StatusSkipped:     lipgloss.NewStyle().Foreground(lipgloss.Color("#ff9e64")),
		store.StatusCancelled:   lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89")),
		store.StatusInterrupted: lipgloss.NewStyle().Foreground(lipgloss.Color("#ff9e64")),
	}
)

const (
	barWidth  = 12
	progCols  = barWidth + 11 // bar(12) + " 67%"(5) + " 4.2GB"(6) = 23
	depsCols  = 6
	speedCols = 8
	etaCols   = 7
	numCols   = 3
	hostCols  = 10
	tmplNameW = 16 // name column width in template table views
)

func (m Model) View() string {
	if m.width == 0 {
		return ""
	}
	if !layout.MinSize(m.width, m.height) {
		return sError.Render(i18n.T("term.too_small", "w", m.width, "h", m.height))
	}

	if m.mode == modeDebugLog {
		return m.renderDebugLog()
	}
	if m.mode == modeDisconnected {
		return m.renderDisconnected()
	}

	if m.showLog {
		return m.viewSplit()
	}
	base := m.viewMain()

	switch m.mode {
	case modeError:
		return layout.OverlayCenter(base, m.renderErrorBox(), m.width, m.height)
	case modeDAG:
		return layout.OverlayCenter(base, m.renderDAG(), m.width, m.height)
	case modeDep:
		return layout.OverlayCenter(base, m.renderDepEditor(), m.width, m.height)
	case modeChoice:
		return layout.OverlayCenter(base, m.renderChoiceModal(), m.width, m.height)
	case modeWarn:
		return layout.OverlayCenter(base, m.renderWarnModal(), m.width, m.height)
	case modeInstalling:
		return layout.OverlayCenter(base, m.renderInstallingModal(), m.width, m.height)
	case modeSudo:
		return layout.OverlayCenter(base, m.renderSudoModal(), m.width, m.height)
	}
	return base
}

package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/ZeroCode0c/moonshell/i18n"
	"github.com/ZeroCode0c/moonshell/tuikit/layout"
)

// ── Disconnected (full-screen, terminal) ──────────────────────────────────────

func (m Model) renderDisconnected() string {
	return sError.Render(i18n.T("disconnected"))
}

// ── Debug log (full-screen) ───────────────────────────────────────────────────

func (m Model) renderDebugLog() string {
	headerLines := 2
	footerLines := 2
	visibleRows := m.height - headerLines - footerLines
	if visibleRows < 1 {
		visibleRows = 1
	}

	startIdx, endIdx := m.debugScroll.Window(len(m.debugLog), visibleRows)

	var b strings.Builder

	title := "  " + i18n.T("debug.title", "n", len(m.debugLog))
	b.WriteString(sHeader.Render(layout.PadRight(title, m.width)))
	b.WriteRune('\n')
	b.WriteString(layout.HRule(m.width, sSep))
	b.WriteRune('\n')

	msgW := m.width - 2 - 5 - 1 - 12 - 2
	if msgW < 10 {
		msgW = 10
	}
	shown := m.debugLog[startIdx:endIdx]
	for _, e := range shown {
		var levelStr string
		var msgStyle lipgloss.Style
		switch e.level {
		case debugErr:
			levelStr = sDebugErr.Render("ERR ")
			msgStyle = sError
		case debugWarn:
			levelStr = sDebugWarn.Render("WARN")
			msgStyle = sDebugWarn
		case debugInfo:
			levelStr = sDebugInf.Render("INF ")
			msgStyle = sDebugMsg
		default:
			levelStr = "    "
			msgStyle = sDebugCont
		}
		ts := sDebugTs.Render(e.ts.Format("15:04:05.000"))
		msg := msgStyle.Render(layout.Truncate(e.msg, msgW))
		line := fmt.Sprintf("  %s %s  %s", levelStr, ts, msg)
		b.WriteString(layout.PadRight(line, m.width))
		b.WriteRune('\n')
	}

	for i := len(shown); i < visibleRows; i++ {
		b.WriteString(strings.Repeat(" ", m.width))
		b.WriteRune('\n')
	}

	b.WriteString(layout.HRule(m.width, sSep))
	b.WriteRune('\n')
	b.WriteString(m.renderFooter())
	return b.String()
}

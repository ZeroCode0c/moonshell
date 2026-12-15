package tui

import (
	"fmt"
	"strings"

	"github.com/ZeroCode0c/moonshell/i18n"
	"github.com/ZeroCode0c/moonshell/tuikit/layout"
	"github.com/ZeroCode0c/moonshell/tuikit/widget"
)

// ── Split log view ────────────────────────────────────────────────────────────

func (m Model) viewSplit() string {
	leftW := m.width / 2
	rightW := m.width - leftW - 1

	leftLines := strings.Split(m.viewMainWidth(leftW), "\n")
	rightLines := m.viewLog(rightW)

	maxLines := len(leftLines)
	if len(rightLines) > maxLines {
		maxLines = len(rightLines)
	}

	var b strings.Builder
	sepChar := sSep.Render("│")
	for i := 0; i < maxLines; i++ {
		l := ""
		if i < len(leftLines) {
			l = leftLines[i]
		}
		r := ""
		if i < len(rightLines) {
			r = rightLines[i]
		}
		b.WriteString(layout.PadRight(l, leftW))
		b.WriteString(sepChar)
		b.WriteString(layout.PadRight(r, rightW))
		if i < maxLines-1 {
			b.WriteRune('\n')
		}
	}
	return b.String()
}

func (m Model) viewMainWidth(w int) string {
	m2 := m
	m2.width = w
	m2.showLog = false
	return m2.viewMain()
}

func (m Model) viewLog(w int) []string {
	title := " " + i18n.T("log.title")
	if len(m.tasks) > 0 {
		t := m.tasks[m.cursor]
		title = " " + i18n.T("log.title_task", "name", layout.Truncate(t.DisplayName(), w-8))
	}

	headerLines := 4
	footerLines := 2
	visibleRows := m.height - headerLines - footerLines
	if visibleRows < 1 {
		visibleRows = 1
	}

	logContent := m.currentLogLines()
	hasMore := len(logContent) > visibleRows
	start, end := m.logScroll.Window(len(logContent), visibleRows)
	logContent = logContent[start:end]

	if !m.logScroll.AtBottom() {
		title += sKey.Faint(true).Render(fmt.Sprintf(" ↑%d", m.logScroll.Offset))
	}

	lines := make([]string, 0, m.height)
	lines = append(lines, sHeader.Render(layout.PadRight(title, w)))
	lines = append(lines, layout.HRule(w, sSep))

	for _, l := range logContent {
		lines = append(lines, layout.PadRight(widget.RenderLogLine(l), w))
	}
	for len(lines) < m.height-2 {
		lines = append(lines, strings.Repeat(" ", w))
	}
	lines = append(lines, layout.HRule(w, sSep))
	footer := "  " + i18n.T("log.close")
	if hasMore {
		footer += "  " + i18n.T("log.scroll")
	}
	lines = append(lines, sDim.Render(layout.PadRight(footer, w)))
	return lines
}

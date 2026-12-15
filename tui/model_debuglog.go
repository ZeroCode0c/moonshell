package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
)

// Debug log levels, shared between model.go (appendDebug) and view_debug.go
// (renderDebugLog's level → color switch).
const (
	debugErr  = "ERR"
	debugWarn = "WARN"
	debugInfo = "INF"
	debugCont = "   " // continuation line of a multi-line entry
)

// debugEntry is one line in the system event log.
type debugEntry struct {
	ts    time.Time
	level string // debugErr, debugWarn, debugInfo, or debugCont
	msg   string // single display line (no embedded \n)
}

const debugMaxLines = 1000

// ── Debug log ─────────────────────────────────────────────────────────────

// appendDebug appends a system event to the debug log ring buffer.
// Multi-line messages are split so each entry is exactly one display line.
// When the user has scrolled up (debugScroll > 0), the view is kept frozen.
func (m *Model) appendDebug(level, msg string) {
	lines := strings.Split(strings.TrimRight(msg, "\n"), "\n")
	for i, l := range lines {
		lv := level
		if i > 0 {
			lv = "   " // continuation line
		}
		m.debugLog = append(m.debugLog, debugEntry{ts: time.Now(), level: lv, msg: l})
	}
	if len(m.debugLog) > debugMaxLines {
		m.debugLog = m.debugLog[len(m.debugLog)-debugMaxLines:]
	}
	if level == debugErr || level == debugWarn {
		m.debugBadge++
	}
	m.debugScroll.AdjustForNewLines(len(lines))
}

func (m Model) updateDebugLog(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	headerLines := 2
	footerLines := 2
	visibleRows := m.height - headerLines - footerLines
	if visibleRows < 1 {
		visibleRows = 1
	}
	switch {
	case key.Matches(msg, keys.Up):
		m.debugScroll.Up(1)
		m.debugScroll.Clamp(len(m.debugLog), visibleRows)
	case key.Matches(msg, keys.Down):
		m.debugScroll.Down(1)
	case msg.String() == "g":
		total := len(m.debugLog)
		m.debugScroll.Offset = total - visibleRows
		if m.debugScroll.Offset < 0 {
			m.debugScroll.Offset = 0
		}
	case msg.String() == "G":
		m.debugScroll.Reset()
	case msg.String() == "c":
		m.copyDebugToClipboard()
	case key.Matches(msg, keys.Escape), key.Matches(msg, keys.Quit):
		m.mode = modeNormal
	}
	return m, nil
}

func (m *Model) copyDebugToClipboard() {
	if len(m.debugLog) == 0 {
		return
	}
	var sb strings.Builder
	for _, e := range m.debugLog {
		fmt.Fprintf(&sb, "%s  %-4s  %s\n", e.ts.Format("15:04:05.000"), e.level, e.msg)
	}
	copyToClipboard(sb.String())
}

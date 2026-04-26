package tui

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"shellscheduler/store"
	"shellscheduler/tui/layout"
)

// ── Eldritch dark theme ───────────────────────────────────────────────────────

var (
	sHeader   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#a48cf4"))
	sSep      = lipgloss.NewStyle().Foreground(lipgloss.Color("#3b3d57"))
	sColHdr   = lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89")).Bold(true)
	sCursor   = lipgloss.NewStyle().Foreground(lipgloss.Color("#ff9e64")).Bold(true)
	sSelected = lipgloss.NewStyle().Background(lipgloss.Color("#2a2b3d"))
	sDim      = lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89"))
	sPrompt   = lipgloss.NewStyle().Foreground(lipgloss.Color("#7aa2f7")).Bold(true)
	sError    = lipgloss.NewStyle().Foreground(lipgloss.Color("#f7768e"))
	sBarFill  = lipgloss.NewStyle().Foreground(lipgloss.Color("#a48cf4"))
	sBarEmpty = lipgloss.NewStyle().Foreground(lipgloss.Color("#3b3d57"))
	sBorder   = lipgloss.NewStyle().Foreground(lipgloss.Color("#3b3d57"))
	sLogOut   = lipgloss.NewStyle().Foreground(lipgloss.Color("#cdd6f4"))
	sLogErr   = lipgloss.NewStyle().Foreground(lipgloss.Color("#ff9e64"))
	sKey      = lipgloss.NewStyle().Foreground(lipgloss.Color("#e0af68"))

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
	barWidth   = 12
	progCols   = barWidth + 11 // bar(12) + " 67%"(5) + " 4.2GB"(6) = 23
	statusCols = 11
	depsCols   = 6
	speedCols  = 8
	etaCols    = 7
	numCols    = 3
	hostCols   = 10
)

func (m Model) View() string {
	if m.width == 0 {
		return ""
	}
	if !layout.MinSize(m.width, m.height) {
		return sError.Render(fmt.Sprintf("terminal too small (%dx%d, need 40x8)", m.width, m.height))
	}

	if m.showLog {
		return m.viewSplit()
	}
	base := m.viewMain()

	switch m.mode {
	case modeError:
		return overlayCenter(base, m.renderErrorBox(), m.width, m.height)
	case modeDAG:
		return overlayCenter(base, m.renderDAG(), m.width, m.height)
	case modeDep:
		return overlayCenter(base, m.renderDepEditor(), m.width, m.height)
	case modeChoice:
		return overlayCenter(base, m.renderChoiceModal(), m.width, m.height)
	case modeWarn:
		return overlayCenter(base, m.renderWarnModal(), m.width, m.height)
	case modeInstalling:
		return overlayCenter(base, m.renderInstallingModal(), m.width, m.height)
	}
	return base
}

// ── Main view ─────────────────────────────────────────────────────────────────

func (m Model) viewMain() string {
	var b strings.Builder
	b.WriteString(m.renderHeader())
	b.WriteRune('\n')
	b.WriteString(layout.HRule(m.width, sSep))
	b.WriteRune('\n')
	b.WriteString(m.renderColHeaders())
	b.WriteRune('\n')
	b.WriteString(layout.HRule(m.width, sSep))
	b.WriteRune('\n')

	headerLines := 4
	footerLines := 2
	visibleRows := m.height - headerLines - footerLines
	if visibleRows < 1 {
		visibleRows = 1
	}

	start := 0
	if m.cursor >= visibleRows {
		start = m.cursor - visibleRows + 1
	}
	end := start + visibleRows
	if end > len(m.tasks) {
		end = len(m.tasks)
	}

	prevWasDraft := false
	for i := start; i < end; i++ {
		t := m.tasks[i]
		isDraft := t.Status == store.StatusDraft
		// separator line between non-draft and draft sections
		if isDraft && !prevWasDraft && i > start {
			b.WriteString(sDim.Render(strings.Repeat("╌", m.width)))
			b.WriteRune('\n')
			visibleRows-- // consumed a visual line
		}
		prevWasDraft = isDraft

		row := m.renderRow(i, t)
		if i == m.cursor {
			b.WriteString(sSelected.Render(row))
		} else {
			b.WriteString(row)
		}
		b.WriteRune('\n')
	}

	if len(m.tasks) == 0 {
		b.WriteString(sDim.Render("  no tasks — press [a] to add, [?] for menu"))
		b.WriteRune('\n')
		visibleRows--
	}

	// Fill remaining rows.
	rendered := end - start
	for i := rendered; i < visibleRows; i++ {
		b.WriteRune('\n')
	}

	b.WriteString(layout.HRule(m.width, sSep))
	b.WriteRune('\n')
	b.WriteString(m.renderFooter())

	return b.String()
}

func (m Model) renderHeader() string {
	var run, paused, blocked, queued, draft int
	for _, t := range m.tasks {
		switch t.Status {
		case store.StatusRunning:
			run++
		case store.StatusPaused:
			paused++
		case store.StatusBlocked:
			blocked++
		case store.StatusQueued:
			queued++
		case store.StatusDraft:
			draft++
		}
	}
	s := fmt.Sprintf("  shellscheduler   pool:%d   run:%d  paused:%d  blocked:%d  queued:%d  draft:%d",
		m.poolSize, run, paused, blocked, queued, draft)
	// Append host connection dots.
	if len(m.hosts) > 0 {
		s += "   "
		for _, h := range m.hosts {
			st := m.hostStatus[h.ID]
			dot := "○"
			if st == "connected" {
				dot = "●"
			} else if st == "installing" || st == "connecting" {
				dot = "◌"
			}
			s += dot + h.Alias + " "
		}
	}
	return sHeader.Render(layout.PadRight(s, m.width))
}

func (m Model) hasRemoteHosts() bool {
	return len(m.hosts) > 0
}

func (m Model) labelWidth() int {
	fixed := 2 + numCols + 2 + statusCols + 2 + depsCols + 2 + progCols + 2 + speedCols + 2 + etaCols + 2
	if m.hasRemoteHosts() {
		fixed += hostCols + 2
	}
	w := m.width - fixed
	if w < 20 {
		return 20
	}
	if w > 55 {
		return 55
	}
	return w
}

func (m Model) renderColHeaders() string {
	lw := m.labelWidth()
	var s string
	if m.hasRemoteHosts() {
		s = fmt.Sprintf("  %*s  %-*s  %-*s  %-*s  %-*s  %-*s  %-*s  %-*s",
			numCols, "#",
			statusCols, "STATUS",
			hostCols, "HOST",
			lw, "TASK",
			depsCols, "DEPS",
			progCols, "PROGRESS",
			speedCols, "SPEED",
			etaCols, "ETA",
		)
	} else {
		s = fmt.Sprintf("  %*s  %-*s  %-*s  %-*s  %-*s  %-*s  %-*s",
			numCols, "#",
			statusCols, "STATUS",
			lw, "TASK",
			depsCols, "DEPS",
			progCols, "PROGRESS",
			speedCols, "SPEED",
			etaCols, "ETA",
		)
	}
	return sColHdr.Render(layout.PadRight(s, m.width))
}

func (m Model) renderRow(idx int, t *store.Task) string {
	lw := m.labelWidth()

	cur := " "
	if idx == m.cursor {
		cur = sCursor.Render("▶")
	}

	num := fmt.Sprintf("%*d", numCols, idx+1)

	st := statusStyleFor(t.Status)
	statusStr := st.Render(layout.PadRight(t.Status.String(), statusCols))

	label := renderTaskLabel(t, lw)

	deps := "--"
	if len(t.DependsOn) > 0 {
		nums := make([]string, 0, len(t.DependsOn))
		for _, id := range t.DependsOn {
			nums = append(nums, "#"+m.taskNum(id))
		}
		deps = strings.Join(nums, ",")
	}
	depsStr := layout.PadRight(layout.Truncate(deps, depsCols), depsCols)

	prog := renderProgress(t)
	spd := layout.PadRight(renderSpeed(t), speedCols)
	eta := layout.PadRight(renderETA(t), etaCols)

	var row string
	if m.hasRemoteHosts() {
		hostStr := layout.PadRight(layout.Truncate(m.hostAlias(t.HostID), hostCols), hostCols)
		if t.HostID != "" {
			hostStr = sDim.Render(hostStr)
		}
		row = fmt.Sprintf("  %s %s  %s  %s  %s  %s  %s  %s  %s",
			cur, num, statusStr, hostStr, label, depsStr, prog, spd, eta)
	} else {
		row = fmt.Sprintf("  %s %s  %s  %s  %s  %s  %s  %s",
			cur, num, statusStr, label, depsStr, prog, spd, eta)
	}

	if t.ErrMsg != "" {
		row += "  " + sError.Render(layout.Truncate(t.ErrMsg, 35))
	}

	return layout.PadRight(row, m.width)
}

func (m Model) renderFooter() string {
	switch m.mode {
	case modeAdd:
		return sPrompt.Render("  add › ") + m.cmdInput.View() + "  " + sDim.Render("[esc] cancel")
	case modeEditCmd:
		return sPrompt.Render("  edit cmd › ") + m.cmdInput.View() + "  " + sDim.Render("[esc] cancel")
	case modeTemplateName:
		return sPrompt.Render("  template name › ") + m.cmdInput.View() + "  " + sDim.Render("[esc] cancel")
	case modeTemplateEditCmd:
		return sPrompt.Render("  template cmd › ") + m.cmdInput.View() + "  " + sDim.Render("[esc] cancel")
	case modeWorkDir:
		return sPrompt.Render("  workdir › ") + m.wdInput.View() + "  " + sDim.Render("[esc] cancel")
	case modeChoice:
		hint := "  [↑↓/kj] navigate  [key] or [↵] select  [esc] back"
		if strings.HasPrefix(m.choiceTitle, "Run on") || m.choiceTitle == "Change host" {
			hint = "  [key] select host  [esc] back to command"
		}
		return sDim.Render(hint)
	case modeDep:
		return sDim.Render("  [↑↓] navigate  [enter/space] toggle  [esc] save & close")
	case modePool:
		return sPrompt.Render(fmt.Sprintf("  pool [%d] › ", m.poolSize)) +
			m.poolInput.View() + "  " + sDim.Render("[esc/↵] save")
	case modeWarn:
		return sError.Render("  [↵] run anyway   [esc] cancel")
	case modeError:
		return sDim.Render("  [esc] close")
	case modeDAG:
		return sDim.Render("  [esc] close dag view")
	case modeHostAlias:
		return sPrompt.Render("  new host alias › ") + m.cmdInput.View() + "  " + sDim.Render("[esc] cancel")
	case modeHostSSHAddr:
		return sPrompt.Render("  SSH address › ") + m.cmdInput.View() + "  " + sDim.Render("[esc] cancel")
	case modeInstalling:
		return sPrompt.Render("  installing " + m.installHostAlias + " › ") +
			sDim.Render(m.installMsg) + "  " + sDim.Render("[esc] close")
	default:
		return sDim.Render("  [j/k] navigate  [J/K] reorder  [?] menu")
	}
}

// ── Split log view ────────────────────────────────────────────────────────────

func (m Model) viewSplit() string {
	leftW := m.width / 2
	rightW := m.width - leftW - 1 // 1 for separator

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
	title := " LOG"
	if len(m.tasks) > 0 {
		t := m.tasks[m.cursor]
		title = " LOG: " + layout.Truncate(t.DisplayName(), w-8)
	}

	headerLines := 4
	footerLines := 2
	visibleRows := m.height - headerLines - footerLines
	if visibleRows < 1 {
		visibleRows = 1
	}

	lines := make([]string, 0, m.height)
	lines = append(lines, sHeader.Render(layout.PadRight(title, w)))
	lines = append(lines, layout.HRule(w, sSep))

	logContent := m.currentLogLines()
	if len(logContent) > visibleRows {
		logContent = logContent[len(logContent)-visibleRows:]
	}

	for _, l := range logContent {
		lines = append(lines, layout.PadRight(renderLogLine(l), w))
	}
	for len(lines) < m.height-2 {
		lines = append(lines, strings.Repeat(" ", w))
	}
	lines = append(lines, layout.HRule(w, sSep))
	lines = append(lines, sDim.Render(layout.PadRight("  [l] close log", w)))
	return lines
}

// ── Progress rendering ────────────────────────────────────────────────────────

func renderProgress(t *store.Task) string {
	const extra = progCols - barWidth // = 11

	fill := func(filled int) string {
		if filled < 0 {
			filled = 0
		}
		if filled > barWidth {
			filled = barWidth
		}
		return sBarFill.Render(strings.Repeat("█", filled)) +
			sBarEmpty.Render(strings.Repeat("░", barWidth-filled))
	}

	switch t.Status {
	case store.StatusDraft:
		return sDim.Render(strings.Repeat("·", barWidth)) + strings.Repeat(" ", extra)
	case store.StatusDone:
		return fill(barWidth) + " 100%" + strings.Repeat(" ", extra-5)
	case store.StatusQueued:
		return fill(0) + strings.Repeat(" ", extra)
	case store.StatusBlocked:
		return sDim.Render(fmt.Sprintf("%-*s", progCols, "BLOCKED"))
	case store.StatusFailed:
		return sError.Render(fmt.Sprintf("%-*s", progCols, "FAILED"))
	case store.StatusSkipped:
		return sDim.Render(fmt.Sprintf("%-*s", progCols, "SKIPPED"))
	case store.StatusCancelled, store.StatusInterrupted:
		return sDim.Render(fmt.Sprintf("%-*s", progCols, t.Status.String()))
	}

	// RUNNING or PAUSED
	if t.Progress >= 0 {
		pct := int(t.Progress * 100)
		filled := int(t.Progress * float64(barWidth))
		pctPart := fmt.Sprintf(" %3d%%", pct)
		if t.BytesDone > 0 {
			return fill(filled) + pctPart + " " + formatBytesBar(t.BytesDone)
		}
		return fill(filled) + pctPart + strings.Repeat(" ", extra-5)
	}

	if t.BytesDone > 0 {
		return fill(0) + " " + formatBytesBar(t.BytesDone) + strings.Repeat(" ", extra-6)
	}
	return sDim.Render(strings.Repeat("·", barWidth)) + "  ···" + strings.Repeat(" ", extra-5)
}

func renderSpeed(t *store.Task) string {
	if t.Status != store.StatusRunning || t.Speed <= 0 {
		return "--"
	}
	return formatBytes(t.Speed) + "/s"
}

func renderETA(t *store.Task) string {
	switch t.Status {
	case store.StatusDone:
		return "done"
	case store.StatusRunning:
		if t.ETA < 0 {
			return "--"
		}
		d := t.ETA.Round(time.Second)
		h := int(d.Hours())
		min := int(d.Minutes()) % 60
		sec := int(d.Seconds()) % 60
		if h > 0 {
			return fmt.Sprintf("%d:%02d:%02d", h, min, sec)
		}
		return fmt.Sprintf("%d:%02d", min, sec)
	}
	return "--"
}

func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%dB", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%cB", float64(n)/float64(div), "KMGTPE"[exp])
}

func formatBytesBar(n int64) string {
	s := formatBytes(n)
	if len(s) > 5 {
		s = s[:5]
	}
	return fmt.Sprintf("%-5s", s)
}

func renderTaskLabel(t *store.Task, width int) string {
	prefix := ""
	prefixW := 0
	if t.WorkDir != "" {
		abbr := abbreviateDir(t.WorkDir) + " "
		w := layout.Width(abbr)
		if w < width/2 {
			prefix = sDim.Render(abbr)
			prefixW = w
		}
	}
	cmd := layout.Truncate(t.DisplayName(), width-prefixW)
	return layout.PadRight(prefix+cmd, width)
}

func abbreviateDir(path string) string {
	home, _ := os.UserHomeDir()
	if home != "" && strings.HasPrefix(path, home) {
		path = "~" + path[len(home):]
	}
	parts := strings.Split(strings.TrimRight(path, "/"), "/")
	if len(parts) <= 2 {
		return path
	}
	return "…/" + strings.Join(parts[len(parts)-2:], "/")
}

func renderLogLine(l string) string {
	if strings.HasPrefix(l, "[out] ") {
		return sLogOut.Render(l[6:])
	}
	if strings.HasPrefix(l, "[err] ") {
		return sLogErr.Render("[err] " + l[6:])
	}
	return sDim.Render(l)
}

func statusStyleFor(s store.Status) lipgloss.Style {
	if st, ok := statusStyle[s]; ok {
		return st
	}
	return sDim
}

// ── Dep editor overlay ────────────────────────────────────────────────────────

func (m Model) renderDepEditor() string {
	list := m.depEditorList()

	boxW := 50
	var b strings.Builder

	editNum := m.taskNum(m.depTaskID)
	editName := ""
	for _, t := range m.tasks {
		if t.ID == m.depTaskID {
			editName = t.DisplayName()
			break
		}
	}
	titleText := fmt.Sprintf(" #%s %s — select deps ", editNum, layout.Truncate(editName, boxW-20))
	titleRaw := layout.Width(titleText)
	pad := boxW - titleRaw
	if pad < 0 {
		pad = 0
	}
	b.WriteString(sBorder.Render("┌"))
	b.WriteString(sHeader.Render(titleText))
	b.WriteString(sBorder.Render(strings.Repeat("─", pad) + "┐"))
	b.WriteRune('\n')

	if len(list) == 0 {
		b.WriteString(sBorder.Render("│"))
		b.WriteString(sDim.Render(layout.PadRight("  (no other tasks)", boxW)))
		b.WriteString(sBorder.Render("│"))
		b.WriteRune('\n')
	}

	for i, t := range list {
		isCycle := m.wouldCreateCycle(m.depTaskID, t.ID)
		checked := "[ ]"
		if isCycle {
			checked = sDim.Render("[⊘]")
		} else if m.hasDep(t.ID) {
			checked = sBarFill.Render("[✓]")
		}
		cur := "  "
		if i == m.depCursor {
			cur = sCursor.Render("▶ ")
		}
		num := fmt.Sprintf("#%-3s", m.taskNum(t.ID))
		labelW := boxW - 2 - 3 - 3 - 4
		label := layout.Truncate(t.DisplayName(), labelW)
		st := statusStyleFor(t.Status)
		if isCycle {
			st = sDim
		}
		line := cur + checked + " " + sDim.Render(num) + st.Render(layout.PadRight(label, labelW))

		b.WriteString(sBorder.Render("│"))
		b.WriteString(layout.PadRight(line, boxW))
		b.WriteString(sBorder.Render("│"))
		b.WriteRune('\n')
	}

	b.WriteString(sBorder.Render("└" + strings.Repeat("─", boxW) + "┘"))
	return b.String()
}

// ── Choice modal ──────────────────────────────────────────────────────────────

func (m Model) renderChoiceModal() string {
	boxW := 52
	var b strings.Builder

	// Title bar.
	titleText := " " + layout.Truncate(m.choiceTitle, boxW-2) + " "
	pad := boxW - layout.Width(titleText)
	if pad < 0 {
		pad = 0
	}
	b.WriteString(sBorder.Render("┌"))
	b.WriteString(sHeader.Render(titleText))
	b.WriteString(sBorder.Render(strings.Repeat("─", pad) + "┐"))
	b.WriteRune('\n')

	// Optional info block.
	if len(m.choiceInfo) > 0 {
		infoStyle := statusStyle[store.StatusPaused]
		if m.choiceDanger {
			infoStyle = sError
		}
		for _, line := range m.choiceInfo {
			b.WriteString(sBorder.Render("│"))
			b.WriteString(infoStyle.Render(layout.PadRight("  "+layout.Truncate(line, boxW-2), boxW)))
			b.WriteString(sBorder.Render("│"))
			b.WriteRune('\n')
		}
		b.WriteString(sBorder.Render("│" + strings.Repeat(" ", boxW) + "│"))
		b.WriteRune('\n')
	}

	// Items.
	for i, item := range m.choiceItems {
		if item.isSep {
			b.WriteString(sBorder.Render("├" + strings.Repeat("─", boxW) + "┤"))
			b.WriteRune('\n')
			continue
		}
		if item.isHdr {
			// Column header row: aligned with item label start (cursor(2)+[k](3)+space(1) = 6).
			inner := layout.PadRight("      "+layout.Truncate(item.Label, boxW-6), boxW)
			b.WriteString(sBorder.Render("│"))
			b.WriteString(sColHdr.Render(inner))
			b.WriteString(sBorder.Render("│"))
			b.WriteRune('\n')
			continue
		}

		cur := "  "
		if i == m.choiceCursor {
			cur = sCursor.Render("▶ ")
		}
		keyBracket := sDim.Render("[") + sKey.Render(item.Key) + sDim.Render("]")
		labelStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#cdd6f4"))
		if item.Danger {
			labelStyle = sError
		}
		labelW := boxW - 2 - 4 - 1 // cursor(2) + [x](3) + space(1)
		label := labelStyle.Render(layout.PadRight(item.Label, labelW))
		line := cur + keyBracket + " " + label

		b.WriteString(sBorder.Render("│"))
		b.WriteString(layout.PadRight(line, boxW))
		b.WriteString(sBorder.Render("│"))
		b.WriteRune('\n')
	}

	b.WriteString(sBorder.Render("└" + strings.Repeat("─", boxW) + "┘"))
	return b.String()
}

// ── Warn modal ────────────────────────────────────────────────────────────────

func (m Model) renderWarnModal() string {
	boxW := 56
	var b strings.Builder

	b.WriteString(sBorder.Render("┌"))
	title := " ⚠  Pre-flight warnings "
	b.WriteString(sError.Render(title))
	pad := boxW - layout.Width(title)
	if pad < 0 {
		pad = 0
	}
	b.WriteString(sBorder.Render(strings.Repeat("─", pad) + "┐"))
	b.WriteRune('\n')

	catStyle := map[string]lipgloss.Style{
		warnCatSyntax:  sError,
		warnCatCmd:     sError,
		warnCatWorkDir: statusStyle[store.StatusPaused],
		warnCatPath:    statusStyle[store.StatusPaused],
	}

	for _, line := range m.warnLines {
		st := sDim
		for cat, s := range catStyle {
			if strings.HasPrefix(line, cat+":") {
				st = s
				break
			}
		}
		inner := layout.Truncate("  "+line, boxW)
		b.WriteString(sBorder.Render("│"))
		b.WriteString(layout.PadRight(st.Render(inner), boxW))
		b.WriteString(sBorder.Render("│"))
		b.WriteRune('\n')
	}

	b.WriteString(sBorder.Render("│" + strings.Repeat(" ", boxW) + "│"))
	b.WriteRune('\n')
	hint := layout.PadRight("  [↵] run anyway    [esc] cancel", boxW)
	b.WriteString(sBorder.Render("│"))
	b.WriteString(sDim.Render(hint))
	b.WriteString(sBorder.Render("│"))
	b.WriteRune('\n')
	b.WriteString(sBorder.Render("└" + strings.Repeat("─", boxW) + "┘"))
	return b.String()
}

// ── Overlays ──────────────────────────────────────────────────────────────────

func (m Model) renderErrorBox() string {
	maxW := m.width - 8
	if maxW < 30 {
		maxW = 30
	}
	var lines []string
	for _, raw := range strings.Split(m.errorText, "\n") {
		for len(raw) > maxW {
			lines = append(lines, raw[:maxW])
			raw = raw[maxW:]
		}
		lines = append(lines, raw)
	}
	return layout.Box(lines, maxW+2, sError, sBorder)
}

// ── Installing modal ──────────────────────────────────────────────────────────

func (m Model) renderInstallingModal() string {
	boxW := 52
	title := " Installing " + m.installHostAlias + " "
	pad := boxW - layout.Width(title)
	if pad < 0 {
		pad = 0
	}
	var b strings.Builder
	b.WriteString(sBorder.Render("┌"))
	b.WriteString(sHeader.Render(title))
	b.WriteString(sBorder.Render(strings.Repeat("─", pad) + "┐"))
	b.WriteRune('\n')

	msgLine := layout.PadRight("  "+layout.Truncate(m.installMsg, boxW-2), boxW)
	b.WriteString(sBorder.Render("│"))
	b.WriteString(sDim.Render(msgLine))
	b.WriteString(sBorder.Render("│"))
	b.WriteRune('\n')

	hint := layout.PadRight("  [esc] dismiss", boxW)
	b.WriteString(sBorder.Render("│"))
	b.WriteString(sDim.Render(hint))
	b.WriteString(sBorder.Render("│"))
	b.WriteRune('\n')
	b.WriteString(sBorder.Render("└" + strings.Repeat("─", boxW) + "┘"))
	return b.String()
}

// overlayCenter places overlay content centered over base.
func overlayCenter(base, overlay string, w, h int) string {
	baseLines := strings.Split(base, "\n")
	ovLines := strings.Split(overlay, "\n")

	ovW := 0
	for _, l := range ovLines {
		if ww := layout.Width(l); ww > ovW {
			ovW = ww
		}
	}
	startRow := (h - len(ovLines)) / 2
	startCol := (w - ovW) / 2
	if startRow < 0 {
		startRow = 0
	}
	if startCol < 0 {
		startCol = 0
	}

	indent := strings.Repeat(" ", startCol)
	for i, ol := range ovLines {
		row := startRow + i
		for len(baseLines) <= row {
			baseLines = append(baseLines, "")
		}
		baseLines[row] = indent + ol
	}
	return strings.Join(baseLines, "\n")
}

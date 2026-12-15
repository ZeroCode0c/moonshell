package tui

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/ZeroCode0c/moonshell/daemon"
	"github.com/ZeroCode0c/moonshell/i18n"
	"github.com/ZeroCode0c/moonshell/store"
	"github.com/ZeroCode0c/moonshell/tuikit/layout"
	"github.com/ZeroCode0c/moonshell/tuikit/widget"
)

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
		if isDraft && !prevWasDraft && i > start {
			b.WriteString(sDim.Render(strings.Repeat("╌", m.width)))
			b.WriteRune('\n')
			visibleRows--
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
		b.WriteString(sDim.Render("  " + i18n.T("table.empty")))
		b.WriteRune('\n')
		visibleRows--
	}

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
	s := "  moonshell   " + i18n.T("header.counts", "pool", m.poolSize, "run", run, "paused", paused,
		"blocked", blocked, "queued", queued, "draft", draft)
	if len(m.hosts) > 0 {
		s += "   "
		for _, h := range m.hosts {
			s += hostStatusDot(m.hostStatus[h.ID]) + h.Alias + " "
		}
	}
	var badges string
	switch m.sudoStatus {
	case daemon.SudoRequired:
		badges += sError.Bold(true).Render(" [" + i18n.T("header.sudo_required") + "] ")
	case daemon.SudoFailed:
		badges += sError.Bold(true).Render(" [" + i18n.T("header.sudo_failed") + "] ")
	}
	if m.debugBadge > 0 {
		badges += sError.Bold(true).Render(fmt.Sprintf(" [!%d] ", m.debugBadge))
	}
	if badges != "" {
		return sHeader.Render(layout.PadRight(s, m.width-layout.Width(badges))) + badges
	}
	return sHeader.Render(layout.PadRight(s, m.width))
}

func (m Model) hasRemoteHosts() bool {
	return len(m.hosts) > 0
}

func (m Model) labelWidth() int {
	fixed := 2 + numCols + 2 + statusCols() + 2 + depsCols + 2 + progCols + 2 + speedCols + 2 + etaCols + 2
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
			statusCols(), i18n.T("col.status"),
			hostCols, i18n.T("col.host"),
			lw, i18n.T("col.task"),
			depsCols, i18n.T("col.deps"),
			progCols, i18n.T("col.progress"),
			speedCols, i18n.T("col.speed"),
			etaCols, i18n.T("col.eta"),
		)
	} else {
		s = fmt.Sprintf("  %*s  %-*s  %-*s  %-*s  %-*s  %-*s  %-*s",
			numCols, "#",
			statusCols(), i18n.T("col.status"),
			lw, i18n.T("col.task"),
			depsCols, i18n.T("col.deps"),
			progCols, i18n.T("col.progress"),
			speedCols, i18n.T("col.speed"),
			etaCols, i18n.T("col.eta"),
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
	statusStr := st.Render(layout.PadRight(statusLabel(t.Status), statusCols()))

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
		return m.inputFooter("footer.add", m.cmdInput.View())
	case modeEditCmd:
		return m.inputFooter("footer.edit_cmd", m.cmdInput.View())
	case modeTemplateName:
		return m.inputFooter("footer.template_name", m.cmdInput.View())
	case modeTemplateEditCmd:
		return m.inputFooter("footer.template_cmd", m.cmdInput.View())
	case modeWorkDir:
		return m.inputFooter("footer.workdir", m.wdInput.View())
	case modeChoice:
		hint := "  " + i18n.T("footer.choice")
		if m.choiceHostPicker {
			hint = "  " + i18n.T("footer.choice_host")
		}
		return sDim.Render(hint)
	case modeDep:
		return sDim.Render("  " + i18n.T("footer.dep"))
	case modePool:
		return sPrompt.Render("  "+i18n.T("footer.pool", "n", m.poolSize)+" ") +
			m.poolInput.View() + "  " + sDim.Render(i18n.T("footer.pool_save"))
	case modeWarn:
		return sError.Render("  " + i18n.T("footer.warn"))
	case modeError:
		return sDim.Render("  " + i18n.T("footer.close"))
	case modeDAG:
		return sDim.Render("  " + i18n.T("footer.dag"))
	case modeHostAlias:
		return m.inputFooter("footer.host_alias", m.cmdInput.View())
	case modeHostSSHAddr:
		return m.inputFooter("footer.ssh_addr", m.cmdInput.View())
	case modeInstalling:
		return sPrompt.Render("  "+i18n.T("footer.installing", "host", m.installHostAlias)+" ") +
			sDim.Render(m.installMsg) + "  " + sDim.Render(i18n.T("footer.close"))
	case modeSudo:
		return sPrompt.Render("  "+i18n.T("footer.sudo")+" ") + m.sudoInput.View() + "  " + sDim.Render(i18n.T("footer.dismiss"))
	case modeDebugLog:
		hint := "  " + i18n.T("footer.debug")
		if !m.debugScroll.AtBottom() {
			hint += "  " + i18n.T("footer.debug_above", "n", m.debugScroll.Offset)
		}
		return sDim.Render(hint)
	default:
		return sDim.Render("  " + i18n.T("footer.normal"))
	}
}

// inputFooter renders a single-line prompt footer: "  <label> <input>  [esc] cancel".
func (m Model) inputFooter(labelKey, input string) string {
	return sPrompt.Render("  "+i18n.T(labelKey)+" ") + input + "  " + sDim.Render(i18n.T("footer.cancel"))
}

// ── Progress rendering ────────────────────────────────────────────────────────

func renderProgress(t *store.Task) string {
	const extra = progCols - barWidth // = 11

	fill := func(filled int) string {
		return widget.Bar(filled, barWidth, sBarFill, sBarEmpty)
	}

	switch t.Status {
	case store.StatusDraft:
		return sDim.Render(strings.Repeat("·", barWidth)) + strings.Repeat(" ", extra)
	case store.StatusDone:
		return fill(barWidth) + " 100%" + strings.Repeat(" ", extra-5)
	case store.StatusQueued:
		return fill(0) + strings.Repeat(" ", extra)
	case store.StatusBlocked:
		return sDim.Render(layout.PadRight(statusLabel(t.Status), progCols))
	case store.StatusFailed:
		return sError.Render(layout.PadRight(statusLabel(t.Status), progCols))
	case store.StatusSkipped:
		return sDim.Render(layout.PadRight(statusLabel(t.Status), progCols))
	case store.StatusCancelled, store.StatusInterrupted:
		return sDim.Render(layout.PadRight(statusLabel(t.Status), progCols))
	}

	// RUNNING or PAUSED
	if t.Progress >= 0 {
		pct := int(t.Progress * 100)
		filled := int(t.Progress * float64(barWidth))
		pctPart := fmt.Sprintf(" %3d%%", pct)
		if t.BytesDone > 0 {
			return fill(filled) + pctPart + " " + widget.FormatBytesBar(t.BytesDone)
		}
		return fill(filled) + pctPart + strings.Repeat(" ", extra-5)
	}

	if t.BytesDone > 0 {
		return fill(0) + " " + widget.FormatBytesBar(t.BytesDone) + strings.Repeat(" ", extra-6)
	}
	return sDim.Render(strings.Repeat("·", barWidth)) + "  ···" + strings.Repeat(" ", extra-5)
}

func renderSpeed(t *store.Task) string {
	if t.Status != store.StatusRunning || t.Speed <= 0 {
		return "--"
	}
	return widget.FormatBytes(t.Speed) + "/s"
}

func renderETA(t *store.Task) string {
	switch t.Status {
	case store.StatusDone:
		return i18n.T("eta.done")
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

// statusLabel is the translated, upper-case name of a task status.
func statusLabel(s store.Status) string {
	return i18n.T("status." + s.String())
}

// statusCols is the STATUS column width: the widest translated status label
// (or the column header), so no language gets its labels cut off.
func statusCols() int {
	w := layout.Width(i18n.T("col.status"))
	for s := store.StatusDraft; s <= store.StatusInterrupted; s++ {
		if lw := layout.Width(statusLabel(s)); lw > w {
			w = lw
		}
	}
	return w
}

func statusStyleFor(s store.Status) lipgloss.Style {
	if st, ok := statusStyle[s]; ok {
		return st
	}
	return sDim
}

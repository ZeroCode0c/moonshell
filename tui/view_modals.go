package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/ZeroCode0c/moonshell/i18n"
	"github.com/ZeroCode0c/moonshell/store"
	"github.com/ZeroCode0c/moonshell/tuikit/layout"
	"github.com/ZeroCode0c/moonshell/tuikit/modal"
)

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
	titleText := " " + i18n.T("deps.title", "num", editNum, "name", layout.Truncate(editName, boxW-20)) + " "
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
		b.WriteString(sDim.Render(layout.PadRight("  "+i18n.T("deps.none"), boxW)))
		b.WriteString(sBorder.Render("│"))
		b.WriteRune('\n')
	}

	for i, entry := range list {
		cur := "  "
		if i == m.depCursor {
			cur = sCursor.Render("▶ ")
		}
		labelW := boxW - 2 - 3 - 3 - 4
		var line string

		if entry.task == nil {
			// Orphaned dep: the task it referenced no longer exists.
			checked := sError.Render("[✓]")
			shortID := entry.id
			if len(shortID) > 8 {
				shortID = shortID[:8]
			}
			label := layout.PadRight(layout.Truncate(i18n.T("deps.deleted", "id", shortID), labelW), labelW)
			line = cur + checked + " " + sError.Render(fmt.Sprintf("#%-3s", "?")) + sError.Render(label)
		} else {
			t := entry.task
			isCycle := m.wouldCreateCycle(m.depTaskID, t.ID)
			checked := "[ ]"
			if isCycle {
				checked = sDim.Render("[⊘]")
			} else if m.hasDep(t.ID) {
				checked = sBarFill.Render("[✓]")
			}
			num := fmt.Sprintf("#%-3s", m.taskNum(t.ID))
			label := layout.Truncate(t.DisplayName(), labelW)
			st := statusStyleFor(t.Status)
			if isCycle {
				st = sDim
			}
			line = cur + checked + " " + sDim.Render(num) + st.Render(layout.PadRight(label, labelW))
		}

		b.WriteString(sBorder.Render("│"))
		b.WriteString(layout.PadRight(line, boxW))
		b.WriteString(sBorder.Render("│"))
		b.WriteRune('\n')
	}

	b.WriteString(sBorder.Render("└" + strings.Repeat("─", boxW) + "┘"))
	return b.String()
}

// ── Choice modal ──────────────────────────────────────────────────────────────

// toModalItems converts the internal choiceItem slice into modal.Item values
// for rendering — the onSelect callbacks are not needed by the renderer.
func toModalItems(items []choiceItem) []modal.Item {
	out := make([]modal.Item, len(items))
	for i, ci := range items {
		out[i] = modal.Item{
			Key:    ci.Key,
			Label:  ci.Label,
			Danger: ci.Danger,
			Sep:    ci.isSep,
			Hdr:    ci.isHdr,
		}
	}
	return out
}

func (m Model) renderChoiceModal() string {
	return modal.Render(
		m.choiceTitle,
		m.choiceInfo,
		m.choiceDanger,
		toModalItems(m.choiceItems),
		m.choiceCursor,
		52,
		_th,
	)
}

// ── Warn modal ────────────────────────────────────────────────────────────────

func (m Model) renderWarnModal() string {
	boxW := 56
	var b strings.Builder

	b.WriteString(sBorder.Render("┌"))
	title := " " + i18n.T("warn.title") + " "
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
		warnCatEnv:     sDebugWarn,
	}

	for _, w := range m.warns {
		st, ok := catStyle[w.Cat]
		if !ok {
			st = sDim
		}
		inner := layout.Truncate("  "+w.String(), boxW)
		b.WriteString(sBorder.Render("│"))
		b.WriteString(layout.PadRight(st.Render(inner), boxW))
		b.WriteString(sBorder.Render("│"))
		b.WriteRune('\n')
	}

	b.WriteString(sBorder.Render("│" + strings.Repeat(" ", boxW) + "│"))
	b.WriteRune('\n')
	hint := layout.PadRight("  "+i18n.T("footer.warn"), boxW)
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
	title := " " + i18n.T("host.installing_title", "host", m.installHostAlias) + " "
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

	hint := layout.PadRight("  "+i18n.T("footer.dismiss"), boxW)
	b.WriteString(sBorder.Render("│"))
	b.WriteString(sDim.Render(hint))
	b.WriteString(sBorder.Render("│"))
	b.WriteRune('\n')
	b.WriteString(sBorder.Render("└" + strings.Repeat("─", boxW) + "┘"))
	return b.String()
}

// ── Sudo modal ────────────────────────────────────────────────────────────────

func (m Model) renderSudoModal() string {
	boxW := 46
	var b strings.Builder

	title := " " + i18n.T("sudo.title") + " "
	pad := boxW - layout.Width(title)
	if pad < 0 {
		pad = 0
	}
	b.WriteString(sBorder.Render("┌"))
	b.WriteString(sHeader.Render(title))
	b.WriteString(sBorder.Render(strings.Repeat("─", pad) + "┐"))
	b.WriteRune('\n')

	infoLine := layout.PadRight("  "+layout.Truncate(i18n.T("sudo.info"), boxW-2), boxW)
	b.WriteString(sBorder.Render("│"))
	b.WriteString(sDim.Render(infoLine))
	b.WriteString(sBorder.Render("│"))
	b.WriteRune('\n')

	blankLine := layout.PadRight("", boxW)
	b.WriteString(sBorder.Render("│"))
	b.WriteString(blankLine)
	b.WriteString(sBorder.Render("│"))
	b.WriteRune('\n')

	pwLine := layout.PadRight("  "+m.sudoInput.View(), boxW)
	b.WriteString(sBorder.Render("│"))
	b.WriteString(pwLine)
	b.WriteString(sBorder.Render("│"))
	b.WriteRune('\n')

	b.WriteString(sBorder.Render("└" + strings.Repeat("─", boxW) + "┘"))
	return b.String()
}

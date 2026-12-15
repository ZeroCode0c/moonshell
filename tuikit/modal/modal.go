// Package modal provides a generic choice-modal renderer and navigation helpers
// for Bubbletea TUI applications.  It has no knowledge of moonshell types;
// the caller supplies items and a Theme from tuikit/theme.
package modal

import (
	"strings"

	"github.com/ZeroCode0c/moonshell/tuikit/layout"
	"github.com/ZeroCode0c/moonshell/tuikit/theme"
)

// Item is one renderable entry in a choice modal.
type Item struct {
	Key    string
	Label  string
	Danger bool
	Sep    bool // visual separator — Key/Label ignored
	Hdr    bool // non-selectable column header — Key ignored
}

// SepItem returns a visual separator item.
func SepItem() Item { return Item{Sep: true} }

// HdrItem returns a non-selectable column-header item.
func HdrItem(label string) Item { return Item{Hdr: true, Label: label} }

// NextSelectable returns the next selectable index after from,
// or from if there is none.
func NextSelectable(items []Item, from int) int {
	for i := from + 1; i < len(items); i++ {
		if !items[i].Sep && !items[i].Hdr {
			return i
		}
	}
	return from
}

// PrevSelectable returns the previous selectable index before from,
// or from if there is none.
func PrevSelectable(items []Item, from int) int {
	for i := from - 1; i >= 0; i-- {
		if !items[i].Sep && !items[i].Hdr {
			return i
		}
	}
	return from
}

// FirstSelectable returns the index of the first selectable item, or 0.
func FirstSelectable(items []Item) int {
	for i, item := range items {
		if !item.Sep && !item.Hdr {
			return i
		}
	}
	return 0
}

// Render renders a generic bordered choice modal.
//
//   - title      — shown in the title bar
//   - infoLines  — optional lines shown above the items (danger-colored when infoDanger)
//   - infoDanger — render infoLines in th.Error instead of th.Dim
//   - items      — the selectable / decorative entries
//   - cursor     — currently highlighted item index
//   - boxW       — inner width of the box (excluding the two border chars)
//   - th         — colour theme
func Render(title string, infoLines []string, infoDanger bool, items []Item, cursor, boxW int, th theme.Theme) string {
	var b strings.Builder

	// Title bar
	titleText := " " + layout.Truncate(title, boxW-2) + " "
	pad := boxW - layout.Width(titleText)
	if pad < 0 {
		pad = 0
	}
	b.WriteString(th.Border.Render("┌"))
	b.WriteString(th.Header.Render(titleText))
	b.WriteString(th.Border.Render(strings.Repeat("─", pad) + "┐"))
	b.WriteRune('\n')

	// Optional info block
	if len(infoLines) > 0 {
		infoStyle := th.Dim
		if infoDanger {
			infoStyle = th.Error
		}
		for _, line := range infoLines {
			b.WriteString(th.Border.Render("│"))
			b.WriteString(infoStyle.Render(layout.PadRight("  "+layout.Truncate(line, boxW-2), boxW)))
			b.WriteString(th.Border.Render("│"))
			b.WriteRune('\n')
		}
		b.WriteString(th.Border.Render("│" + strings.Repeat(" ", boxW) + "│"))
		b.WriteRune('\n')
	}

	// Items
	for i, item := range items {
		switch {
		case item.Sep:
			b.WriteString(th.Border.Render("├" + strings.Repeat("─", boxW) + "┤"))
			b.WriteRune('\n')

		case item.Hdr:
			// Aligned with item label start: cursor(2) + [k](3) + space(1) = 6
			inner := layout.PadRight("      "+layout.Truncate(item.Label, boxW-6), boxW)
			b.WriteString(th.Border.Render("│"))
			b.WriteString(th.ColHdr.Render(inner))
			b.WriteString(th.Border.Render("│"))
			b.WriteRune('\n')

		default:
			cur := "  "
			if i == cursor {
				cur = th.Cursor.Render("▶ ")
			}
			keyBracket := th.Dim.Render("[") + th.Key.Render(item.Key) + th.Dim.Render("]")
			labelStyle := th.Normal
			if item.Danger {
				labelStyle = th.Error
			}
			// labelW: boxW − cursor(2) − [x](3) − space(1)
			labelW := boxW - 2 - 4 - 1
			label := labelStyle.Render(layout.PadRight(item.Label, labelW))
			line := cur + keyBracket + " " + label

			b.WriteString(th.Border.Render("│"))
			b.WriteString(layout.PadRight(line, boxW))
			b.WriteString(th.Border.Render("│"))
			b.WriteRune('\n')
		}
	}

	b.WriteString(th.Border.Render("└" + strings.Repeat("─", boxW) + "┘"))
	return b.String()
}

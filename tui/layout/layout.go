package layout

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// Width returns the visual (display) width of s, stripping ANSI escapes first.
func Width(s string) int {
	return runewidth.StringWidth(stripANSI(s))
}

// Truncate cuts s to at most maxW visual columns, appending "…" if truncated.
func Truncate(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	plain := stripANSI(s)
	w := runewidth.StringWidth(plain)
	if w <= maxW {
		return s
	}
	// Rebuild with a rune walker until we exceed maxW-1 (reserve 1 for "…").
	var b strings.Builder
	cur := 0
	for _, r := range plain {
		rw := runewidth.RuneWidth(r)
		if cur+rw > maxW-1 {
			break
		}
		b.WriteRune(r)
		cur += rw
	}
	return b.String() + "…"
}

// PadRight pads s with spaces on the right to exactly w visual columns.
// If s is wider than w, it is truncated.
func PadRight(s string, w int) string {
	cur := Width(s)
	if cur > w {
		return Truncate(s, w)
	}
	return s + strings.Repeat(" ", w-cur)
}

// PadLeft pads s with spaces on the left to exactly w visual columns.
func PadLeft(s string, w int) string {
	cur := Width(s)
	if cur > w {
		return Truncate(s, w)
	}
	return strings.Repeat(" ", w-cur) + s
}

// SplitColumns divides totalWidth into len(weights) column widths.
// sepWidth is subtracted for each separator (there are len(weights)-1 of them).
// The last column absorbs rounding remainder so sum == totalWidth.
func SplitColumns(totalWidth int, weights []float64, sepWidth int) []int {
	if len(weights) == 0 {
		return nil
	}
	seps := (len(weights) - 1) * sepWidth
	available := totalWidth - seps
	if available < len(weights) {
		available = len(weights)
	}

	// Normalise weights.
	sum := 0.0
	for _, w := range weights {
		sum += w
	}

	cols := make([]int, len(weights))
	used := 0
	for i, w := range weights[:len(weights)-1] {
		cols[i] = int(w / sum * float64(available))
		if cols[i] < 1 {
			cols[i] = 1
		}
		used += cols[i]
	}
	// Last column gets the remainder.
	last := available - used
	if last < 1 {
		last = 1
	}
	cols[len(cols)-1] = last
	return cols
}

// HRule renders a horizontal line of exactly width visual columns using style.
func HRule(width int, style lipgloss.Style) string {
	if width <= 0 {
		return ""
	}
	return style.Render(strings.Repeat("─", width))
}

// Box wraps lines in a border box of exactly width visual columns.
// Interior lines are padded to width-2.
func Box(lines []string, width int, titleStyle, borderStyle lipgloss.Style) string {
	if width < 4 {
		width = 4
	}
	inner := width - 2
	var b strings.Builder

	top := "┌" + strings.Repeat("─", inner) + "┐"
	b.WriteString(borderStyle.Render(top))
	b.WriteRune('\n')

	for _, l := range lines {
		b.WriteString(borderStyle.Render("│"))
		b.WriteString(PadRight(titleStyle.Render(l), inner))
		b.WriteString(borderStyle.Render("│"))
		b.WriteRune('\n')
	}

	bot := "└" + strings.Repeat("─", inner) + "┘"
	b.WriteString(borderStyle.Render(bot))
	return b.String()
}

// MinSize returns true if the terminal is large enough to render.
func MinSize(w, h int) bool { return w >= 40 && h >= 8 }

// ── internal ─────────────────────────────────────────────────────────────────

func stripANSI(s string) string {
	var b strings.Builder
	inEsc := false
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == '\x1b' {
			inEsc = true
			continue
		}
		if inEsc {
			if r == 'm' {
				inEsc = false
			}
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

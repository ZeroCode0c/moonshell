// Package widget provides reusable terminal UI rendering helpers:
// progress bars, byte formatters, and log-line colouriser.
package widget

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Bar renders a filled/empty horizontal progress bar of exactly width cells.
// filled must be in [0, width]; values outside that range are clamped.
func Bar(filled, width int, fillStyle, emptyStyle lipgloss.Style) string {
	if filled < 0 {
		filled = 0
	}
	if filled > width {
		filled = width
	}
	return fillStyle.Render(strings.Repeat("█", filled)) +
		emptyStyle.Render(strings.Repeat("░", width-filled))
}

// FormatBytes returns a compact, human-readable byte count like "4.2GB" or "512B".
func FormatBytes(n int64) string {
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

// FormatBytesBar returns FormatBytes padded/truncated to exactly 5 characters,
// suitable for use inside a fixed-width progress column.
func FormatBytesBar(n int64) string {
	s := FormatBytes(n)
	if len(s) > 5 {
		s = s[:5]
	}
	return fmt.Sprintf("%-5s", s)
}

// RenderLogLine returns line as-is — it was captured from the task's own
// pty (see exec.Run), so it may already carry the program's own ANSI SGR
// color codes verbatim, exactly as a real terminal would show them. A reset
// is appended so an unterminated color code in the program's own output
// can't bleed into whatever the TUI renders right after this line — this
// package intentionally does not add its own styling on top.
func RenderLogLine(line string) string {
	return line + "\x1b[0m"
}

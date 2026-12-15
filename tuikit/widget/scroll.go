package widget

// Scroll tracks bottom-anchored vertical scroll state.
// Offset is the number of lines above the bottom (0 = follow latest).
type Scroll struct {
	Offset int
}

func (s *Scroll) Up(n int) { s.Offset += n }
func (s *Scroll) Down(n int) {
	if s.Offset -= n; s.Offset < 0 {
		s.Offset = 0
	}
}
func (s *Scroll) Reset()         { s.Offset = 0 }
func (s *Scroll) AtBottom() bool { return s.Offset == 0 }

// Clamp corrects Offset given total lines and visible rows.
func (s *Scroll) Clamp(total, visible int) {
	max := total - visible
	if max < 0 {
		max = 0
	}
	if s.Offset > max {
		s.Offset = max
	}
	if s.Offset < 0 {
		s.Offset = 0
	}
}

// Window returns [start, end) indices into a slice of `total` lines.
func (s *Scroll) Window(total, visible int) (start, end int) {
	s.Clamp(total, visible)
	end = total - s.Offset
	start = end - visible
	if start < 0 {
		start = 0
	}
	if end > total {
		end = total
	}
	return
}

// AdjustForNewLines keeps a frozen view frozen when new lines are appended.
// Call before appending; pass how many lines will be added.
func (s *Scroll) AdjustForNewLines(n int) {
	if s.Offset > 0 {
		s.Offset += n
	}
}

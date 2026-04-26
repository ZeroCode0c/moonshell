package progress

// Composite tries each strategy in order, returning the first with done > 0.
type Composite struct{ Strategies []Strategy }

func (c Composite) Measure(pid int) (done, total int64) {
	for _, s := range c.Strategies {
		d, t := s.Measure(pid)
		if d > 0 {
			return d, t
		}
	}
	return 0, -1
}

// None is a no-op strategy (spinner / indeterminate).
type None struct{}

func (None) Measure(_ int) (int64, int64) { return 0, -1 }

package progress

import (
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
)

// StdoutRegex parses percentage from stdout/stderr lines.
// Feed() is called by the I/O goroutine; Measure() is called by the observer.
type StdoutRegex struct {
	pattern *regexp.Regexp
	group   int
	pct     atomic.Int64
}

func NewStdoutRegex(pattern string, group int) (*StdoutRegex, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	s := &StdoutRegex{pattern: re, group: group}
	s.pct.Store(-1)
	return s, nil
}

func (s *StdoutRegex) Feed(line string) {
	line = strings.TrimSpace(line)
	m := s.pattern.FindStringSubmatch(line)
	if m == nil || s.group >= len(m) {
		return
	}
	n, err := strconv.ParseInt(strings.TrimSpace(m[s.group]), 10, 64)
	if err != nil || n < 0 || n > 100 {
		return
	}
	s.pct.Store(n)
}

func (s *StdoutRegex) Measure(_ int) (int64, int64) {
	if p := s.pct.Load(); p >= 0 {
		return p, 100
	}
	return 0, -1
}

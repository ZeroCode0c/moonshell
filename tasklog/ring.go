package tasklog

import "sync"

// Ring is a fixed-capacity circular buffer of strings.
type Ring struct {
	mu   sync.RWMutex
	buf  []string
	cap  int
	head int
	size int
}

func NewRing(capacity int) *Ring {
	return &Ring{buf: make([]string, capacity), cap: capacity}
}

func (r *Ring) Push(line string) {
	r.mu.Lock()
	r.buf[r.head] = line
	r.head = (r.head + 1) % r.cap
	if r.size < r.cap {
		r.size++
	}
	r.mu.Unlock()
}

// Last returns the last n lines (or fewer if less available).
func (r *Ring) Last(n int) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if n > r.size {
		n = r.size
	}
	out := make([]string, n)
	start := (r.head - n + r.cap*2) % r.cap
	for i := range out {
		out[i] = r.buf[(start+i)%r.cap]
	}
	return out
}

func (r *Ring) All() []string { return r.Last(r.size) }
func (r *Ring) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.size
}

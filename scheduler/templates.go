package scheduler

import "github.com/ZeroCode0c/moonshell/store"

// ── Template CRUD ────────────────────────────────────────────────────────────

func (s *Scheduler) Templates() []*store.Template {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*store.Template, len(s.templates))
	copy(out, s.templates)
	return out
}

func (s *Scheduler) AddTemplate(t *store.Template) {
	if t.ID == "" {
		t.ID = newID()
	}
	s.mu.Lock()
	s.templates = append(s.templates, t)
	s.mu.Unlock()
	s.save()
}

func (s *Scheduler) UpdateTemplate(t *store.Template) {
	s.mu.Lock()
	for i, tmpl := range s.templates {
		if tmpl.ID == t.ID {
			s.templates[i] = t
			break
		}
	}
	s.mu.Unlock()
	s.save()
}

func (s *Scheduler) RemoveTemplate(id string) {
	s.mu.Lock()
	for i, t := range s.templates {
		if t.ID == id {
			s.templates = append(s.templates[:i], s.templates[i+1:]...)
			break
		}
	}
	s.mu.Unlock()
	s.save()
}

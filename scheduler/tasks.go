package scheduler

import (
	"fmt"
	"time"

	"github.com/ZeroCode0c/moonshell/store"
)

// ── Task commands ────────────────────────────────────────────────────────────

func (s *Scheduler) ResetTask(id string) {
	s.mu.Lock()
	t := s.byID[id]
	// Allow reset on any non-active, non-draft status.
	if t == nil || t.Status == store.StatusDraft || t.Status.IsActive() {
		s.mu.Unlock()
		return
	}
	t.Status = store.StatusDraft
	resetRuntimeFields(t)
	s.mu.Unlock()
	s.save()
	s.notify(t)
}

func (s *Scheduler) AddTask(t *store.Task) {
	s.mu.Lock()
	if t.ID == "" {
		t.ID = newID()
	}
	if t.Status == 0 {
		t.Status = store.StatusDraft
	}
	resetRuntimeFields(t)
	s.tasks = append(s.tasks, t)
	s.byID[t.ID] = t
	s.mu.Unlock()
	s.save()
	s.notify(t)
}

func (s *Scheduler) CommitTask(id string) {
	s.mu.Lock()
	t := s.byID[id]
	if t == nil || t.Status != store.StatusDraft {
		s.mu.Unlock()
		return
	}
	t.Status = commitStatus(t, s.byID)
	s.mu.Unlock()
	s.save()
	s.notify(t)
	s.schedule()
}

func (s *Scheduler) CommitAll() {
	s.mu.Lock()
	var changed []*store.Task
	for _, t := range s.tasks {
		if t.Status == store.StatusDraft {
			t.Status = commitStatus(t, s.byID)
			changed = append(changed, t)
		}
	}
	s.mu.Unlock()
	if len(changed) > 0 {
		s.save()
		for _, t := range changed {
			s.notify(t)
		}
		s.schedule()
	}
}

func (s *Scheduler) PauseTask(id string) {
	s.mu.Lock()
	t := s.byID[id]
	h := s.handles[id]
	if t == nil || t.Status != store.StatusRunning || h == nil {
		s.mu.Unlock()
		return
	}
	_ = h.Pause()
	t.Status = store.StatusPaused
	s.mu.Unlock()
	s.save()
	s.notify(t)
}

func (s *Scheduler) ResumeTask(id string) {
	s.mu.Lock()
	t := s.byID[id]
	h := s.handles[id]
	if t == nil || t.Status != store.StatusPaused || h == nil {
		s.mu.Unlock()
		return
	}
	_ = h.Resume()
	t.Status = store.StatusRunning
	s.mu.Unlock()
	s.save()
	s.notify(t)
}

func (s *Scheduler) CancelTask(id string) {
	s.mu.Lock()
	t := s.byID[id]
	if t == nil {
		s.mu.Unlock()
		return
	}
	h := s.handles[id]
	if h == nil && t.Status == store.StatusRunning {
		// Process hasn't registered its Handle yet (still inside cmd.Start()
		// in runTask/exec.Run). Mark the cancel so onStart kills it the
		// instant the handle appears, instead of leaving it running for real
		// while the UI already shows "Cancelled".
		s.cancelPending[id] = true
	}
	if t.Status == store.StatusPaused && h != nil {
		_ = h.Resume()
	}
	if h != nil {
		_ = h.Kill()
	}
	t.Status = store.StatusCancelled
	t.FinishedAt = time.Now()
	s.mu.Unlock()
	s.save()
	s.notify(t)
	s.schedule()
}

func (s *Scheduler) RemoveTask(id string) {
	s.mu.Lock()
	t := s.byID[id]
	if t == nil {
		s.mu.Unlock()
		return
	}
	// Kill if active
	h := s.handles[id]
	if h == nil && t.Status == store.StatusRunning {
		s.cancelPending[id] = true // same startup-race guard as CancelTask
	}
	if h != nil {
		if t.Status == store.StatusPaused {
			_ = h.Resume()
		}
		_ = h.Kill()
	}
	delete(s.byID, id)
	delete(s.handles, id)
	for i, task := range s.tasks {
		if task.ID == id {
			s.tasks = append(s.tasks[:i], s.tasks[i+1:]...)
			break
		}
	}
	s.mu.Unlock()
	s.save()
	s.schedule()
}

func (s *Scheduler) MoveUp(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, t := range s.tasks {
		if t.ID == id && i > 0 {
			s.tasks[i-1], s.tasks[i] = s.tasks[i], s.tasks[i-1]
			break
		}
	}
}

func (s *Scheduler) MoveDown(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, t := range s.tasks {
		if t.ID == id && i < len(s.tasks)-1 {
			s.tasks[i], s.tasks[i+1] = s.tasks[i+1], s.tasks[i]
			break
		}
	}
}

func (s *Scheduler) SetCommand(id string, command string) {
	s.mu.Lock()
	t := s.byID[id]
	if t == nil || t.Status != store.StatusDraft {
		s.mu.Unlock()
		return
	}
	t.Command = command
	s.mu.Unlock()
	s.save()
	s.notify(t)
}

func (s *Scheduler) SetWorkDir(id string, dir string) {
	s.mu.Lock()
	t := s.byID[id]
	if t == nil {
		s.mu.Unlock()
		return
	}
	t.WorkDir = dir
	s.mu.Unlock()
	s.save()
	s.notify(t)
}

// SetDeps replaces id's dependency list. Unknown IDs and self-references are
// silently dropped; a candidate list that would create a dependency cycle is
// rejected outright (returns an error, task left unchanged) instead of
// leaving the task permanently BLOCKED with no diagnostic.
func (s *Scheduler) SetDeps(id string, deps []string) error {
	s.mu.Lock()
	t := s.byID[id]
	if t == nil {
		s.mu.Unlock()
		return fmt.Errorf("task %q not found", id)
	}
	clean := make([]string, 0, len(deps))
	for _, d := range deps {
		if d == id {
			continue
		}
		if _, ok := s.byID[d]; !ok {
			continue
		}
		clean = append(clean, d)
	}
	if wouldCreateCycle(id, clean, s.byID) {
		s.mu.Unlock()
		return fmt.Errorf("dependency cycle detected for task %q", id)
	}
	deps = clean
	t.DependsOn = deps
	// Re-evaluate blocked status if still in draft/blocked/queued.
	if t.Status == store.StatusBlocked && dagReady(t, s.byID) {
		t.Status = store.StatusQueued
	}
	s.mu.Unlock()
	s.save()
	s.notify(t)
	s.schedule()
	return nil
}

// GetTask returns a snapshot of the task with the given ID, or nil.
func (s *Scheduler) GetTask(id string) *store.Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.byID[id]
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

// SetHostID changes the host a DRAFT task will run on.
func (s *Scheduler) SetHostID(id, hostID string) {
	s.mu.Lock()
	t := s.byID[id]
	if t == nil || t.Status != store.StatusDraft {
		s.mu.Unlock()
		return
	}
	t.HostID = hostID
	s.mu.Unlock()
	s.save()
	s.notify(t)
}

func (s *Scheduler) SetPoolSize(n int) {
	if n < 1 {
		n = 1
	}
	s.mu.Lock()
	s.poolSize = n
	s.mu.Unlock()
	s.save()
	s.schedule()
}

func (s *Scheduler) CancelAll() {
	s.mu.Lock()
	var active []*store.Task
	for _, t := range s.tasks {
		if t.Status.IsActive() {
			active = append(active, t)
		}
	}
	s.mu.Unlock()
	for _, t := range active {
		s.CancelTask(t.ID)
	}
}

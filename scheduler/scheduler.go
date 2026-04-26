package scheduler

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"time"

	execpkg "shellscheduler/exec"
	"shellscheduler/progress"
	"shellscheduler/store"
	"shellscheduler/tasklog"
)

// Event is emitted whenever task state changes.
type Event struct {
	Task     *store.Task   // snapshot of the changed task (copied)
	LogLine  *tasklog.Line // non-nil when this is a log line event
	PoolSize int
}

// Scheduler manages the DAG, pool, and task execution.
type Scheduler struct {
	mu        sync.Mutex
	tasks     []*store.Task
	byID      map[string]*store.Task
	handles   map[string]*execpkg.Handle
	templates []*store.Template
	poolSize  int
	logDir    string

	broadcast func(Event)
	saveState func()
}

func New(poolSize int, logDir string, broadcast func(Event), saveState func()) *Scheduler {
	return &Scheduler{
		byID:      make(map[string]*store.Task),
		handles:   make(map[string]*execpkg.Handle),
		poolSize:  poolSize,
		logDir:    logDir,
		broadcast: broadcast,
		saveState: saveState,
	}
}

func (s *Scheduler) LoadTasks(tasks []*store.Task) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tasks = tasks
	s.byID = make(map[string]*store.Task, len(tasks))
	for _, t := range tasks {
		s.byID[t.ID] = t
	}
}

func (s *Scheduler) LoadTemplates(templates []*store.Template) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if templates == nil {
		templates = []*store.Template{}
	}
	s.templates = templates
}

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

func (s *Scheduler) ResetTask(id string) {
	s.mu.Lock()
	t := s.byID[id]
	// Allow reset on any non-active, non-draft status.
	if t == nil || t.Status == store.StatusDraft || t.Status.IsActive() {
		s.mu.Unlock()
		return
	}
	t.Status = store.StatusDraft
	t.Progress = -1
	t.BytesDone = 0
	t.BytesTotal = -1
	t.Speed = 0
	t.ETA = -1
	t.ErrMsg = ""
	t.StartedAt = time.Time{}
	t.FinishedAt = time.Time{}
	t.LogPath = ""
	s.mu.Unlock()
	s.save()
	s.notify(t)
}

// ── Public commands ───────────────────────────────────────────────────────────

func (s *Scheduler) AddTask(t *store.Task) {
	s.mu.Lock()
	if t.ID == "" {
		t.ID = newID()
	}
	if t.Status == 0 {
		t.Status = store.StatusDraft
	}
	t.Progress = -1
	t.ETA = -1
	t.BytesTotal = -1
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
	if dagReady(t, s.byID) {
		t.Status = store.StatusQueued
	} else {
		t.Status = store.StatusBlocked
	}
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
			if dagReady(t, s.byID) {
				t.Status = store.StatusQueued
			} else {
				t.Status = store.StatusBlocked
			}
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
	h := s.handles[id]
	if t == nil {
		s.mu.Unlock()
		return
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
	if h := s.handles[id]; h != nil {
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

func (s *Scheduler) SetDeps(id string, deps []string) {
	s.mu.Lock()
	t := s.byID[id]
	if t == nil {
		s.mu.Unlock()
		return
	}
	t.DependsOn = deps
	// Re-evaluate blocked status if still in draft/blocked/queued.
	if t.Status == store.StatusBlocked && dagReady(t, s.byID) {
		t.Status = store.StatusQueued
	}
	s.mu.Unlock()
	s.save()
	s.notify(t)
	s.schedule()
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

func (s *Scheduler) Snapshot() ([]*store.Task, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tasks, pool := s.snapshotLocked()
	return tasks, pool
}

// snapshotLocked must be called with s.mu held.
func (s *Scheduler) snapshotLocked() ([]*store.Task, int) {
	out := make([]*store.Task, len(s.tasks))
	for i, t := range s.tasks {
		cp := *t
		out[i] = &cp
	}
	return out, s.poolSize
}

func (s *Scheduler) PoolSize() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.poolSize
}

// ── Internal ─────────────────────────────────────────────────────────────────

func (s *Scheduler) schedule() {
	s.mu.Lock()
	var toRun []*store.Task
	running := 0
	for _, t := range s.tasks {
		if t.Status.IsActive() {
			running++
		}
	}
	for _, t := range s.tasks {
		if running >= s.poolSize {
			break
		}
		if t.Status == store.StatusQueued {
			toRun = append(toRun, t)
			t.Status = store.StatusRunning
			t.StartedAt = time.Now()
			running++
		}
	}
	s.mu.Unlock()

	for _, t := range toRun {
		s.notify(t)
		go s.runTask(t)
	}
}

func (s *Scheduler) runTask(t *store.Task) {
	_ = os.MkdirAll(s.logDir, 0755)
	logPath := filepath.Join(s.logDir, fmt.Sprintf("%s-%d.log", t.ID, time.Now().Unix()))

	broadcast := s.broadcast
	outW, _ := tasklog.NewWriter(t.ID, "out", logPath, func(l tasklog.Line) {
		broadcast(Event{Task: s.taskSnapshot(t.ID), LogLine: &l})
	})
	errW, _ := tasklog.NewWriter(t.ID, "err", logPath, func(l tasklog.Line) {
		broadcast(Event{Task: s.taskSnapshot(t.ID), LogLine: &l})
	})
	if outW == nil {
		outW, _ = tasklog.NewWriter(t.ID, "out", os.DevNull, nil)
	}
	if errW == nil {
		errW, _ = tasklog.NewWriter(t.ID, "err", os.DevNull, nil)
	}

	s.mu.Lock()
	t.LogPath = logPath
	s.mu.Unlock()

	strat := buildStrategy(t)
	handleCh := make(chan *execpkg.Handle, 1)
	progressCh := make(chan execpkg.ProgressUpdate, 32)
	ctx := context.Background()

	// Receive handle as soon as process starts.
	go func() {
		h := <-handleCh
		if h == nil {
			return
		}
		s.mu.Lock()
		s.handles[t.ID] = h
		s.mu.Unlock()
	}()

	// Forward progress updates to task state.
	go func() {
		for upd := range progressCh {
			s.mu.Lock()
			live := s.byID[t.ID]
			if live != nil && live.Status.IsActive() {
				live.BytesDone = upd.Done
				live.BytesTotal = upd.Total
				live.Speed = upd.Speed
				live.ETA = upd.ETA
				live.Progress = upd.Pct
			}
			s.mu.Unlock()
			s.notify(t)
		}
	}()

	result := execpkg.Run(ctx, t, strat, outW, errW, handleCh, progressCh)
	close(progressCh) // drains the progress goroutine above
	outW.Close()
	errW.Close()

	s.mu.Lock()
	live := s.byID[t.ID]
	delete(s.handles, t.ID)
	if live != nil && live.Status != store.StatusCancelled {
		live.FinishedAt = time.Now()
		if result.ExitCode == 0 {
			live.Status = store.StatusDone
			live.Progress = 1.0
		} else {
			live.Status = store.StatusFailed
			live.ErrMsg = result.ErrMsg
		}
		dagPropagate(live, s.byID)
	}
	// Snapshot all tasks for broadcast (under lock).
	snaps, pool := s.snapshotLocked()
	s.mu.Unlock()

	s.save()
	broadcast(Event{PoolSize: pool})
	for _, snap := range snaps {
		broadcast(Event{Task: snap, PoolSize: pool})
	}
	s.schedule()
}

func (s *Scheduler) taskSnapshot(id string) *store.Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.byID[id]; t != nil {
		cp := *t
		return &cp
	}
	return nil
}

func (s *Scheduler) notify(t *store.Task) {
	if s.broadcast == nil {
		return
	}
	s.mu.Lock()
	cp := *t
	ps := s.poolSize
	s.mu.Unlock()
	s.broadcast(Event{Task: &cp, PoolSize: ps})
}

func (s *Scheduler) save() {
	if s.saveState != nil {
		s.saveState()
	}
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func newID() string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 6)
	for i := range b {
		b[i] = chars[rand.Intn(len(chars))]
	}
	return string(b)
}

func buildStrategy(t *store.Task) progress.Strategy {
	return progress.ForCommand(t.Command, t.WorkDir, t.ProgressCfg)
}

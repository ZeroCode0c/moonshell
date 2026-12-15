package scheduler

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"time"

	execpkg "github.com/ZeroCode0c/moonshell/exec"
	"github.com/ZeroCode0c/moonshell/progress"
	"github.com/ZeroCode0c/moonshell/store"
	"github.com/ZeroCode0c/moonshell/tasklog"
)

// Event is emitted whenever task state changes.
type Event struct {
	Task     *store.Task   // snapshot of the changed task (copied)
	LogLine  *tasklog.Line // non-nil when this is a log line event
	PoolSize int
}

// Scheduler manages the DAG, pool, and task execution. Task commands
// (AddTask, CommitTask, CancelTask, ...) live in tasks.go; template CRUD
// lives in templates.go.
type Scheduler struct {
	mu      sync.Mutex
	tasks   []*store.Task
	byID    map[string]*store.Task
	handles map[string]*execpkg.Handle
	// cancelPending marks tasks whose cancel/removal was requested before
	// their Handle existed yet (still inside exec.Run's cmd.Start()). The
	// onStart callback in runTask checks this and kills the process the
	// instant the handle becomes available, instead of letting it run to
	// completion untracked while the UI already shows it as terminated.
	cancelPending map[string]bool
	templates     []*store.Template
	poolSize      int
	logDir        string

	broadcast func(Event)
	saveState func()
}

func New(poolSize int, logDir string, broadcast func(Event), saveState func()) *Scheduler {
	return &Scheduler{
		byID:          make(map[string]*store.Task),
		handles:       make(map[string]*execpkg.Handle),
		cancelPending: make(map[string]bool),
		poolSize:      poolSize,
		logDir:        logDir,
		broadcast:     broadcast,
		saveState:     saveState,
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
	// One writer, not one per stream: the task runs behind a pty (see
	// exec.Run) with stdout/stderr merged into a single real-terminal stream.
	logW, _ := tasklog.NewWriter(t.ID, logPath, func(l tasklog.Line) {
		broadcast(Event{Task: s.taskSnapshot(t.ID), LogLine: &l})
	})
	if logW == nil {
		logW, _ = tasklog.NewWriter(t.ID, os.DevNull, nil)
	}

	s.mu.Lock()
	t.LogPath = logPath
	s.mu.Unlock()

	strat := buildStrategy(t)
	progressCh := make(chan execpkg.ProgressUpdate, 32)
	ctx := context.Background()

	// onStart registers the handle synchronously as soon as the process
	// starts (see exec.Run's doc comment) — no goroutine handoff, so it can
	// never lose a race against a task that finishes instantly. If a cancel
	// was requested while the handle didn't exist yet, kill on arrival
	// instead of leaking a running, untracked process.
	onStart := func(h *execpkg.Handle) {
		if h == nil {
			return
		}
		s.mu.Lock()
		if s.cancelPending[t.ID] {
			delete(s.cancelPending, t.ID)
			s.mu.Unlock()
			_ = h.Kill()
			return
		}
		s.handles[t.ID] = h
		s.mu.Unlock()
	}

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

	result := execpkg.Run(ctx, t, strat, logW, onStart, progressCh)
	close(progressCh) // drains the progress goroutine above
	logW.Close()

	s.mu.Lock()
	live := s.byID[t.ID]
	delete(s.handles, t.ID)
	delete(s.cancelPending, t.ID)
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

// resetRuntimeFields sets t's runtime/progress fields back to their "not
// started" defaults. Shared by AddTask (fresh DRAFT) and ResetTask (recycling
// a terminal task back to DRAFT) so the two lists of "what counts as a fresh
// task" can't drift apart when a new runtime field is added later.
func resetRuntimeFields(t *store.Task) {
	t.Progress = -1
	t.BytesDone = 0
	t.BytesTotal = -1
	t.Speed = 0
	t.ETA = -1
	t.ErrMsg = ""
	t.StartedAt = time.Time{}
	t.FinishedAt = time.Time{}
	t.LogPath = ""
}

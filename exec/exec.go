package exec

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"shellscheduler/progress"
	"shellscheduler/store"
)

// Handle allows controlling a running process group.
type Handle struct {
	pgid int
	pid  int
}

func (h *Handle) PID() int { return h.pid }

func (h *Handle) Pause() error  { return syscall.Kill(-h.pgid, syscall.SIGSTOP) }
func (h *Handle) Resume() error { return syscall.Kill(-h.pgid, syscall.SIGCONT) }
func (h *Handle) Kill() error   { return syscall.Kill(-h.pgid, syscall.SIGKILL) }

// Result is the outcome of a completed task.
type Result struct {
	ExitCode int
	ErrMsg   string
}

// ProgressUpdate is sent periodically while a task runs.
type ProgressUpdate struct {
	Done  int64
	Total int64
	Speed int64
	ETA   time.Duration
	Pct   float64
}

// Run executes the task, streaming stdout/stderr to the provided writers.
// It returns a Handle immediately via handleCh when the process starts.
// Progress updates are sent to progressCh. Run blocks until the process exits.
func Run(
	ctx context.Context,
	task *store.Task,
	strategy progress.Strategy,
	stdout, stderr io.Writer,
	handleCh chan<- *Handle,
	progressCh chan<- ProgressUpdate,
) Result {
	shell := task.Shell
	if shell == "" {
		shell = os.Getenv("SHELL")
	}
	if shell == "" {
		shell = "/bin/bash"
	}

	cmd := exec.CommandContext(ctx, shell, "-c", task.Command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if task.WorkDir != "" {
		cmd.Dir = task.WorkDir
	}
	if len(task.Env) > 0 {
		env := os.Environ()
		for k, v := range task.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}

	// If strategy is a LineFeeder, tee both stdout and stderr through it so
	// that tools emitting progress on either stream are handled (wget, ffmpeg,
	// rsync --info=progress2, etc.).
	actualStdout := stdout
	var stderrBuf bytes.Buffer
	actualStderr := io.Writer(io.MultiWriter(stderr, &stderrBuf))
	if feeder, ok := strategy.(progress.LineFeeder); ok {
		lfw := &lineFeedWriter{feeder: feeder}
		actualStdout = io.MultiWriter(stdout, lfw)
		actualStderr = io.MultiWriter(stderr, &stderrBuf, lfw)
	}
	cmd.Stdout = actualStdout
	cmd.Stderr = actualStderr

	if err := cmd.Start(); err != nil {
		if handleCh != nil {
			handleCh <- nil
		}
		return Result{ExitCode: -1, ErrMsg: err.Error()}
	}

	h := &Handle{pgid: cmd.Process.Pid, pid: cmd.Process.Pid}
	if handleCh != nil {
		handleCh <- h
	}

	// innerCtx is cancelled when the process exits, stopping the observer.
	innerCtx, innerCancel := context.WithCancel(ctx)
	defer innerCancel()

	obsDone := make(chan struct{})
	if strategy != nil && progressCh != nil {
		go observe(innerCtx, h, strategy, progressCh, obsDone)
	} else {
		close(obsDone)
	}

	err := cmd.Wait()
	innerCancel() // signal observer to stop
	<-obsDone    // wait for it to actually exit

	if err != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		exitCode := -1
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		}
		return Result{ExitCode: exitCode, ErrMsg: msg}
	}
	return Result{ExitCode: 0}
}

// observe polls the progress strategy every 500ms and sends updates.
func observe(ctx context.Context, h *Handle, s progress.Strategy, ch chan<- ProgressUpdate, done chan struct{}) {
	defer close(done)

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	var lastDone int64
	var lastTime time.Time

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			pid := h.pid
			done2, total := s.Measure(pid)

			var speed int64
			eta := time.Duration(-1)
			if !lastTime.IsZero() && done2 > lastDone {
				elapsed := now.Sub(lastTime).Seconds()
				if elapsed > 0 {
					speed = int64(float64(done2-lastDone) / elapsed)
				}
				if speed > 0 && total > 0 && done2 < total {
					eta = time.Duration(float64(total-done2)/float64(speed)) * time.Second
				}
			}
			lastDone = done2
			lastTime = now

			pct := float64(-1)
			if total > 0 && done2 >= 0 {
				p := float64(done2) / float64(total)
				if p > 1 {
					p = 1
				}
				pct = p
			}

			select {
			case ch <- ProgressUpdate{Done: done2, Total: total, Speed: speed, ETA: eta, Pct: pct}:
			default:
			}
		}
	}
}

// lineFeedWriter adapts a LineFeeder to io.Writer, buffering by lines.
type lineFeedWriter struct {
	feeder progress.LineFeeder
	buf    []byte
}

func (w *lineFeedWriter) Write(p []byte) (n int, err error) {
	n = len(p)
	w.buf = append(w.buf, p...)
	for {
		// Split on both \n and \r so tools that use carriage-return progress
		// updates (7z, rar, wget, ffmpeg…) are fed without waiting for \n.
		idx := bytes.IndexAny(w.buf, "\n\r")
		if idx < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf[:idx]), "\r\n")
		w.feeder.Feed(line)
		w.buf = w.buf[idx+1:]
	}
	return
}

package exec

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"

	"github.com/ZeroCode0c/moonshell/progress"
	"github.com/ZeroCode0c/moonshell/store"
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

// Run executes the task behind a pty, so the task sees a real terminal on
// stdout/stderr and emits its own ANSI colors/progress redraws exactly like
// it would in an interactive shell — output is a single merged stream (a
// real terminal doesn't distinguish stdout from stderr either) written
// verbatim to output. onStart is invoked synchronously right after the
// process starts (with the new Handle, or nil if cmd.Start() failed) —
// synchronously, not via a goroutine+channel handoff, so a caller
// registering the handle can never lose a race against a task that finishes
// (or is cancelled) instantly. Progress updates are sent to progressCh. Run
// blocks until the process exits and all of its output has been written.
func Run(
	ctx context.Context,
	task *store.Task,
	strategy progress.Strategy,
	output io.Writer,
	onStart func(*Handle),
	progressCh chan<- ProgressUpdate,
) Result {
	shell := ResolveShell(task.Shell)

	cmd := exec.CommandContext(ctx, shell, ShellArgs(shell, task.Command)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if task.WorkDir != "" {
		cmd.Dir = task.WorkDir
	}

	env := os.Environ()
	for k, v := range task.Env {
		env = append(env, k+"="+v)
	}
	// SUDO_ASKPASS lets a `sudo` inside this task fetch the password the user
	// gave moonshell (via the TUI's sudo prompt) from the daemon on demand.
	// This isn't optional/cosmetic: sudo's own credential cache is scoped by
	// tty or by the identity of whichever process authenticated, and neither
	// ever matches here — the daemon has no tty at all (it's fully detached,
	// see cmd/moonshell/main.go's Setsid), and every task is a brand new
	// process, so no cache scoping mode except a system-wide one could ever
	// let a task's `sudo` see a ticket the daemon obtained. Only set when the
	// helper script actually exists (written by the daemon at startup); a
	// stale/missing path would otherwise surface as a confusing askpass
	// failure instead of sudo's normal "no terminal" message.
	if _, err := os.Stat(store.AskpassScriptPath()); err == nil {
		env = append(env, "SUDO_ASKPASS="+store.AskpassScriptPath())
	}
	cmd.Env = env

	// ShellArgs adds -i for bash/zsh (see its doc comment) so the task inherits
	// aliases/functions/PATH tweaks from the user's shell rc files. Without a
	// controlling terminal, bash -i prints two startup warnings; filter them
	// out so they don't show up as fake errors in every bash task's log.
	// (The pty below makes isatty() succeed, but doesn't make it *the*
	// controlling terminal — the daemon that spawns every task has none of
	// its own, and that "no controlling terminal" property is inherited
	// across fork/exec — so bash still hits this on every task.)
	output = wrapBashStartupNoise(shell, output)

	// Real pty instead of plain pipes: a tool decides whether to emit color
	// codes / fancy progress redraws based on isatty(stdout), which is false
	// for a pipe — so without this, tasks always got plain, uncolored text
	// even from tools that would gladly colorize for a human running them by
	// hand. stdout and stderr share the single slave fd, same as a real
	// terminal (there's no way to keep them "separate" once both are tied to
	// the same tty device) — see tasklog.Writer / daemon.Evt, which dropped
	// their out/err distinction accordingly. cmd.Stdin is deliberately left
	// unset (-> /dev/null, instant EOF) rather than also wired to the pty:
	// a task that tries to read stdin should fail fast like today, not hang
	// forever waiting for input nobody can ever type into a headless daemon.
	ptmx, pts, err := pty.Open()
	if err != nil {
		return Result{ExitCode: -1, ErrMsg: "open pty: " + err.Error()}
	}
	// A freshly opened pty reports a 0x0 window size until told otherwise,
	// which confuses tools that ask the terminal how wide it is before
	// deciding how to format progress bars/columnar output (they'd either
	// divide by zero internally or silently assume something degenerate).
	// This log is a scrollback panel, not a fixed-size screen, so there's no
	// "real" size to report — pick a generously wide one so tools format for
	// a normal terminal instead of a tiny/zero one.
	_ = pty.Setsize(ptmx, &pty.Winsize{Rows: 50, Cols: 200})
	cmd.Stdout = pts
	cmd.Stderr = pts

	// If strategy is a LineFeeder, tee the merged stream through it too, so
	// tools emitting progress on either stream are handled (wget, ffmpeg,
	// rsync --info=progress2, etc.) — simpler than before since there's only
	// one stream to tap now.
	var tailBuf bytes.Buffer
	actualOutput := io.Writer(io.MultiWriter(output, &tailBuf))
	if feeder, ok := strategy.(progress.LineFeeder); ok {
		actualOutput = io.MultiWriter(output, &tailBuf, &lineFeedWriter{feeder: feeder})
	}

	if err := cmd.Start(); err != nil {
		_ = ptmx.Close()
		_ = pts.Close()
		return Result{ExitCode: -1, ErrMsg: err.Error()}
	}
	_ = pts.Close() // our copy; the child kept its own duplicate across fork/exec

	// Pump the pty master -> actualOutput until the child's side closes.
	// Reading a pty master after every slave fd has closed returns EIO on
	// Linux (not io.EOF) — that, like io.EOF, just means "done", not a real
	// error.
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		buf := make([]byte, 32*1024)
		for {
			n, rerr := ptmx.Read(buf)
			if n > 0 {
				_, _ = actualOutput.Write(buf[:n])
			}
			if rerr != nil {
				return
			}
		}
	}()

	h := &Handle{pgid: cmd.Process.Pid, pid: cmd.Process.Pid}
	if onStart != nil {
		onStart(h)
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

	waitErr := cmd.Wait()
	innerCancel() // signal observer to stop
	<-obsDone     // wait for it to actually exit

	<-pumpDone       // drain whatever output is still in flight
	_ = ptmx.Close() // release the master side now that we're done reading

	if waitErr != nil {
		msg := strings.TrimSpace(tailBuf.String())
		if msg == "" {
			msg = waitErr.Error()
		}
		exitCode := -1
		if exitErr, ok := waitErr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		}
		return Result{ExitCode: exitCode, ErrMsg: msg}
	}
	return Result{ExitCode: 0}
}

// ResolveShell picks which shell to run a task with. Priority:
//  1. task.Shell — explicit per-task override.
//  2. The user's actual login shell, looked up in the system user database
//     (same source `chsh`/`login` use) — NOT the $SHELL env var. $SHELL is
//     just whatever the daemon process happened to inherit at the moment it
//     was launched; since the daemon is long-running and doesn't restart
//     when the user changes shells or edits their config, that snapshot can
//     go stale. Looking the shell up fresh, per task, means moonshell never
//     has to know or care whether aliases live in a plain ~/.zshrc, a
//     home-manager-generated symlink into the Nix store, or anything else —
//     it just asks the OS which shell this user runs, the same way an
//     actual login/terminal session would.
//  3. $SHELL, if the user-database lookup is unavailable (e.g. no `getent`).
//  4. /bin/sh — guaranteed to exist per POSIX. (Not /bin/bash: that path
//     doesn't exist at all on NixOS, where every binary lives under
//     /nix/store or /run/current-system/sw/bin.)
func ResolveShell(taskShell string) string {
	if taskShell != "" {
		return taskShell
	}
	if sh := loginShell(); sh != "" {
		return sh
	}
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	return "/bin/sh"
}

// loginShell looks up the current user's shell via `getent passwd`, which
// resolves through NSS (local /etc/passwd, LDAP, systemd-homed, ...) the
// same way the login process itself does. Returns "" if unavailable.
func loginShell() string {
	out, err := exec.Command("getent", "passwd", strconv.Itoa(os.Getuid())).Output()
	if err != nil {
		return ""
	}
	fields := strings.Split(strings.TrimSpace(string(out)), ":")
	if len(fields) != 7 || fields[6] == "" {
		return ""
	}
	return fields[6]
}

// ShellArgs returns the argv (excluding the shell binary itself) used to run
// command. bash and zsh only source their rc/profile files — where users
// define aliases, shell functions, and PATH tweaks (nvm, pyenv, home-manager
// session vars, etc.) — for interactive and/or login shells; a plain
// `bash -c "cmd"` runs with none of that loaded, which is confusing when a
// command that works fine typed by hand fails here with "command not found".
// -i -l makes bash/zsh start up exactly like the user's normal terminal
// session would (interactive rc files AND login/profile files), so tasks
// inherit the same aliases/functions/PATH the user has on this machine,
// regardless of which mechanism (dotfiles, home-manager, oh-my-zsh, ...)
// defines them. Other shells (sh, dash, fish, ...) are left alone: fish
// already sources config.fish unconditionally, and -i/-l have no equivalent
// meaning for POSIX sh/dash.
func ShellArgs(shell, command string) []string {
	switch filepath.Base(shell) {
	case "bash", "zsh":
		return []string{"-i", "-l", "-c", command}
	default:
		return []string{"-c", command}
	}
}

// bashJobControlNoise is the startup warnings bash -i prints to stderr when
// launched without a controlling terminal (always true here — the daemon has
// none). They're a side effect of ShellArgs' -i, not the task, so
// wrapBashStartupNoise drops them instead of letting them show up as fake
// errors in every bash task's log.
func bashJobControlNoise(line string) bool {
	return line == "bash: no job control in this shell" ||
		strings.HasPrefix(line, "bash: cannot set terminal process group")
}

// wrapBashStartupNoise wraps w to drop bash's job-control startup warnings.
// Only bash emits them (verified: zsh -i prints nothing extra), and only in
// the first couple of lines, so the filter inspects at most startupFilterLines
// lines before becoming a transparent passthrough for the rest of the task.
func wrapBashStartupNoise(shell string, w io.Writer) io.Writer {
	if filepath.Base(shell) != "bash" {
		return w
	}
	return &bashNoiseFilter{dst: w}
}

const startupFilterLines = 2

type bashNoiseFilter struct {
	dst       io.Writer
	buf       []byte
	linesSeen int
}

func (w *bashNoiseFilter) Write(p []byte) (int, error) {
	n := len(p)
	if w.linesSeen >= startupFilterLines {
		return w.dst.Write(p)
	}
	w.buf = append(w.buf, p...)
	for w.linesSeen < startupFilterLines {
		idx := bytes.IndexByte(w.buf, '\n')
		if idx < 0 {
			break
		}
		line := w.buf[:idx]
		w.buf = w.buf[idx+1:]
		w.linesSeen++
		// The pty translates \n -> \r\n (ONLCR), so line carries a trailing
		// \r here; strip it only for the comparison — the noise check is
		// exact-text-based and would otherwise never match.
		if bashJobControlNoise(strings.TrimSuffix(string(line), "\r")) {
			continue
		}
		if _, err := w.dst.Write(append(line, '\n')); err != nil {
			return n, err
		}
	}
	if w.linesSeen >= startupFilterLines && len(w.buf) > 0 {
		rest := w.buf
		w.buf = nil
		if _, err := w.dst.Write(rest); err != nil {
			return n, err
		}
	}
	return n, nil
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

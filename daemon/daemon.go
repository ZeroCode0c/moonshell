package daemon

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"sync"

	"github.com/ZeroCode0c/moonshell/scheduler"
	"github.com/ZeroCode0c/moonshell/store"
	"github.com/ZeroCode0c/moonshell/tasklog"
)

// Daemon listens on a Unix socket and dispatches commands to the scheduler.
// It can also listen on a TCP port (to act as a remote daemon target) and
// connect to other remote daemons as a hub. Host/remote-connection management
// lives in remote.go; sudo orchestration lives in sudoctl.go (sudo.go holds
// the raw sudo exec wrappers those build on).
type Daemon struct {
	sched    *scheduler.Scheduler
	sockPath string
	token    string // TCP auth token; empty = no auth required

	mu      sync.Mutex
	clients map[net.Conn]*client

	// hosts: list of configured remote daemons
	hosts        []*store.Host
	remotes      map[string]*remoteConn        // hostID → connection
	cancelRemote map[string]context.CancelFunc // hostID → cancel reconnect loop
	taskHost     map[string]string             // taskID → hostID (for routing commands)
	save         func()

	// forward defaults to d.forwardToRemote; tests override it to exercise
	// moveTaskToRemote's DRAFT-preservation-on-failure behavior without a
	// real TCP connection.
	forward func(hostID string, cmd Cmd) error

	logger *log.Logger // non-nil when --debug is active

	sudoMu     sync.Mutex
	sudoStatus string        // last known sudo status ("", SudoOK, SudoRequired, …)
	sudoDone   chan struct{} // non-nil when keepalive goroutine is running
	// sudoPassword is kept only while sudoStatus == SudoOK, cleared the
	// moment the keepalive detects the timestamp lapsed. Served to tasks via
	// the askpass helper (see sudoctl.go, exec.Run) — sudo's own credential
	// cache can never be visible to a task's process (the daemon has no tty
	// at all, and every task is a fresh process), so this is how a
	// moonshell-authenticated sudo session actually reaches task execution.
	sudoPassword string
}

type client struct {
	conn net.Conn
	enc  *json.Encoder
}

func New(sched *scheduler.Scheduler, sockPath string, token string, hosts []*store.Host, save func()) *Daemon {
	if hosts == nil {
		hosts = []*store.Host{}
	}
	d := &Daemon{
		sched:        sched,
		sockPath:     sockPath,
		token:        token,
		clients:      make(map[net.Conn]*client),
		hosts:        hosts,
		remotes:      make(map[string]*remoteConn),
		cancelRemote: make(map[string]context.CancelFunc),
		taskHost:     make(map[string]string),
		save:         save,
	}
	d.forward = d.forwardToRemote
	return d
}

// Run starts the Unix socket listener. Blocks until the listener fails.
func (d *Daemon) Run() error {
	_ = os.Remove(d.sockPath)
	ln, err := net.Listen("unix", d.sockPath)
	if err != nil {
		return fmt.Errorf("listen unix: %w", err)
	}
	defer ln.Close()
	defer os.Remove(d.sockPath)
	// Whoever can connect controls the daemon (and can fetch the cached sudo
	// password through CmdAskpassGet), so never rely on the umask: owner only.
	if err := os.Chmod(d.sockPath, 0o600); err != nil {
		return fmt.Errorf("chmod socket: %w", err)
	}

	// Connect to all configured remote hosts in the background.
	for _, h := range d.hosts {
		d.startConnectRemote(h)
	}

	if err := d.writeAskpassScript(); err != nil {
		d.dlog("writeAskpassScript: %v", err)
	}
	go d.checkSudoAsync()

	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		go d.handleUnix(conn)
	}
}

// RunTCP starts an additional TCP listener on addr (e.g. ":8787").
// It validates the auth token on each new connection before processing commands.
func (d *Daemon) RunTCP(addr string) error {
	if d.token == "" {
		return errors.New("refusing to listen on TCP without a token")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen tcp %s: %w", addr, err)
	}
	defer ln.Close()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		go d.handleTCP(conn)
	}
}

// ── Connection handlers ───────────────────────────────────────────────────────

// tokenOK reports whether cmd is an Auth carrying the configured token,
// compared in constant time. Always false when no token is configured.
func (d *Daemon) tokenOK(cmd Cmd) bool {
	if d.token == "" || cmd.Type != CmdAuth {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(cmd.Token), []byte(d.token)) == 1
}

func (d *Daemon) handleUnix(conn net.Conn) {
	defer conn.Close()
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	enc := json.NewEncoder(conn)
	for sc.Scan() {
		var cmd Cmd
		if err := json.Unmarshal(sc.Bytes(), &cmd); err != nil {
			_ = enc.Encode(Evt{Type: EvtError, Msg: err.Error()})
			continue
		}
		d.dispatch(conn, enc, cmd)
	}
	d.mu.Lock()
	delete(d.clients, conn)
	d.mu.Unlock()
}

func (d *Daemon) handleTCP(conn net.Conn) {
	defer conn.Close()
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	enc := json.NewEncoder(conn)

	// First message must be Auth. A daemon without a token never accepts TCP
	// clients (RunTCP refuses to start, this is defense in depth): an
	// unauthenticated TCP listener would be remote command execution.
	if !sc.Scan() {
		return
	}
	var auth Cmd
	if err := json.Unmarshal(sc.Bytes(), &auth); err != nil || !d.tokenOK(auth) {
		_ = enc.Encode(Evt{Type: EvtError, Msg: ErrAuthFailed})
		return
	}
	_ = enc.Encode(Evt{Type: EvtAuthOK})

	for sc.Scan() {
		var cmd Cmd
		if err := json.Unmarshal(sc.Bytes(), &cmd); err != nil {
			_ = enc.Encode(Evt{Type: EvtError, Msg: err.Error()})
			continue
		}
		// The cached sudo password is only for the local askpass helper.
		if cmd.Type == CmdAskpassGet {
			_ = enc.Encode(Evt{Type: EvtError, Msg: "askpass is only available on the local socket"})
			continue
		}
		d.dispatch(conn, enc, cmd)
	}
	d.mu.Lock()
	delete(d.clients, conn)
	d.mu.Unlock()
}

// ── Command dispatch ──────────────────────────────────────────────────────────

// resolveRoute decides whether cmd should be forwarded to a remote daemon
// instead of handled locally: true when the command targets a task ID that's
// already routed to a host, and the command type isn't one of the
// host-management commands that must always run locally regardless of which
// host a task happens to be routed to. Pure function of its inputs so the
// routing decision can be unit tested without a real scheduler or network
// connection.
func resolveRoute(cmd Cmd, taskHost map[string]string) (hostID string, routed bool) {
	skipRouting := cmd.Type == CmdRemoveHost || cmd.Type == CmdInstallHost ||
		cmd.Type == CmdSetHost || cmd.Type == CmdAddHost
	if cmd.ID == "" || skipRouting {
		return "", false
	}
	hostID = taskHost[cmd.ID]
	return hostID, hostID != ""
}

func (d *Daemon) dispatch(conn net.Conn, enc *json.Encoder, cmd Cmd) {
	// Route commands for tasks that already live on a remote daemon.
	d.mu.Lock()
	taskHostSnapshot := make(map[string]string, len(d.taskHost))
	for k, v := range d.taskHost {
		taskHostSnapshot[k] = v
	}
	d.mu.Unlock()
	if hostID, routed := resolveRoute(cmd, taskHostSnapshot); routed {
		if err := d.forwardToRemote(hostID, cmd); err != nil {
			_ = enc.Encode(Evt{Type: EvtError, Msg: err.Error()})
		}
		return
	}

	switch cmd.Type {
	case CmdSubscribe:
		d.mu.Lock()
		d.clients[conn] = &client{conn: conn, enc: enc}
		d.mu.Unlock()
		tasks, pool := d.sched.Snapshot()
		templates := d.sched.Templates()
		allTasks := d.mergeRemoteTasks(tasks)
		_ = enc.Encode(Evt{
			Type:       EvtStateSnapshot,
			Tasks:      allTasks,
			PoolSize:   pool,
			Templates:  templates,
			Hosts:      d.hostsCopy(),
			HostStatus: d.hostStatusMap(),
			HostMsg:    d.hostMsgMap(),
		})
		// Replay last known sudo status so clients that connect after the check
		// still receive it.
		d.sudoMu.Lock()
		st := d.sudoStatus
		d.sudoMu.Unlock()
		if st != "" {
			_ = enc.Encode(Evt{Type: EvtSudoStatus, SudoStatus: st})
		}

	case CmdGetState:
		tasks, pool := d.sched.Snapshot()
		templates := d.sched.Templates()
		allTasks := d.mergeRemoteTasks(tasks)
		_ = enc.Encode(Evt{
			Type:       EvtStateSnapshot,
			Tasks:      allTasks,
			PoolSize:   pool,
			Templates:  templates,
			Hosts:      d.hostsCopy(),
			HostStatus: d.hostStatusMap(),
			HostMsg:    d.hostMsgMap(),
		})

	case CmdAddTask:
		if cmd.Task != nil {
			if cmd.HostID != "" {
				if err := d.forwardToRemote(cmd.HostID, cmd); err != nil {
					_ = enc.Encode(Evt{Type: EvtError, Msg: err.Error()})
				}
			} else {
				d.sched.AddTask(cmd.Task)
			}
		}

	case CmdSetHost:
		// Change which host a DRAFT task will run on.
		// The task stays in the local scheduler until committed.
		d.sched.SetHostID(cmd.ID, cmd.HostID)
		d.broadcastState()

	case CmdCommitTask:
		// If the task has a HostID, move it to the remote daemon before committing.
		if t := d.sched.GetTask(cmd.ID); t != nil && t.HostID != "" {
			if !d.moveTaskToRemote(t) {
				_ = enc.Encode(Evt{Type: EvtError, Msg: "cannot commit: " + ErrRemoteOffline})
			}
			return
		}
		d.sched.CommitTask(cmd.ID)
	case CmdCommitAll:
		// Move DRAFT tasks with HostID first; only then commit the remaining local DRAFTs.
		d.commitAllRemoteDrafts()
		d.commitAllLocal()
	case CmdPauseTask:
		d.sched.PauseTask(cmd.ID)
	case CmdResumeTask:
		d.sched.ResumeTask(cmd.ID)
	case CmdCancelTask:
		d.sched.CancelTask(cmd.ID)
	case CmdResetTask:
		d.sched.ResetTask(cmd.ID)

	case CmdAddTemplate:
		if cmd.Template != nil {
			d.sched.AddTemplate(cmd.Template)
			d.broadcastState()
		}
	case CmdUpdateTemplate:
		if cmd.Template != nil {
			d.sched.UpdateTemplate(cmd.Template)
			d.broadcastState()
		}
	case CmdRemoveTemplate:
		d.sched.RemoveTemplate(cmd.ID)
		d.broadcastState()

	case CmdRemoveTask:
		d.sched.RemoveTask(cmd.ID)
		d.broadcastState()
	case CmdMoveUp:
		d.sched.MoveUp(cmd.ID)
		d.broadcastState()
	case CmdMoveDown:
		d.sched.MoveDown(cmd.ID)
		d.broadcastState()
	case CmdSetPool:
		// SetPoolSize doesn't call the scheduler's own notify() unless the
		// new size actually promotes a QUEUED task to Running — with no
		// queued work, nothing would ever tell connected TUIs the pool size
		// changed at all. Broadcast explicitly, matching every other
		// global-state (not single-task) mutation below.
		d.sched.SetPoolSize(cmd.Size)
		d.broadcastState()
	case CmdSetDeps:
		if err := d.sched.SetDeps(cmd.ID, cmd.Deps); err != nil {
			_ = enc.Encode(Evt{Type: EvtError, Msg: err.Error()})
		}
	case CmdSetWorkDir:
		d.sched.SetWorkDir(cmd.ID, cmd.WorkDir)
	case CmdSetCommand:
		d.sched.SetCommand(cmd.ID, cmd.Command)

	case CmdAddHost:
		if cmd.Host != nil {
			d.addHost(cmd.Host)
		}
	case CmdRemoveHost:
		d.removeHost(cmd.ID)
	case CmdInstallHost:
		go d.installHost(cmd.ID)

	case CmdSudoAuth:
		go d.handleSudoAuth(cmd.Password)

	case CmdAskpassGet:
		// Called by the askpass helper script (see sudoctl.go), not the TUI.
		// Any local process that can reach this Unix socket already has full
		// control of the daemon (it can submit `sudo ...` tasks directly),
		// so handing back the cached password here doesn't widen the trust
		// boundary — it's the same boundary the socket's file permissions
		// already draw.
		d.sudoMu.Lock()
		pw := d.sudoPassword
		d.sudoMu.Unlock()
		if pw == "" {
			_ = enc.Encode(Evt{Type: EvtError, Msg: "no cached sudo credential"})
		} else {
			_ = enc.Encode(Evt{Type: EvtAskpassPassword, Password: pw})
		}

	case CmdShutdown:
		d.sched.CancelAll()
		os.Exit(0)
	}
}

// ── Broadcast ─────────────────────────────────────────────────────────────────

// broadcastLocked sends evt to every subscribed local client. Caller must
// already hold d.mu.
func (d *Daemon) broadcastLocked(evt Evt) {
	for conn, c := range d.clients {
		if err := c.enc.Encode(evt); err != nil {
			delete(d.clients, conn)
		}
	}
}

// broadcastEvt acquires d.mu and sends evt to every subscribed local client.
func (d *Daemon) broadcastEvt(evt Evt) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.broadcastLocked(evt)
}

// broadcastError sends an Error event to all subscribed local TUI clients.
func (d *Daemon) broadcastError(msg string) {
	d.broadcastEvt(Evt{Type: EvtError, Msg: msg})
}

// Broadcast sends an event to all subscribed local TUI clients.
func (d *Daemon) Broadcast(ev scheduler.Event) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if ev.LogLine != nil {
		d.broadcastLocked(Evt{
			Type:   EvtLogLine,
			TaskID: ev.LogLine.TaskID,
			Line:   ev.LogLine.Text,
		})
		return
	}

	if ev.Task != nil || ev.PoolSize > 0 {
		tasks, pool := d.sched.Snapshot()
		templates := d.sched.Templates()
		allTasks := d.mergeRemoteTasksLocked(tasks)
		d.broadcastLocked(Evt{
			Type:       EvtStateSnapshot,
			Tasks:      allTasks,
			PoolSize:   pool,
			Templates:  templates,
			Hosts:      d.hostsCopyLocked(),
			HostStatus: d.hostStatusMapLocked(),
			HostMsg:    d.hostMsgMapLocked(),
		})
	}
}

func (d *Daemon) broadcastState() {
	tasks, pool := d.sched.Snapshot()
	templates := d.sched.Templates()
	d.mu.Lock()
	defer d.mu.Unlock()
	allTasks := d.mergeRemoteTasksLocked(tasks)
	d.broadcastLocked(Evt{
		Type:       EvtStateSnapshot,
		Tasks:      allTasks,
		PoolSize:   pool,
		Templates:  templates,
		Hosts:      d.hostsCopyLocked(),
		HostStatus: d.hostStatusMapLocked(),
		HostMsg:    d.hostMsgMapLocked(),
	})
}

// commitAllLocal commits every DRAFT task without a HostID in the local scheduler.
// Called instead of sched.CommitAll() so tasks pending migration to a remote host
// are not accidentally run locally.
func (d *Daemon) commitAllLocal() {
	tasks, _ := d.sched.Snapshot()
	for _, t := range tasks {
		if t.Status == store.StatusDraft && t.HostID == "" {
			d.sched.CommitTask(t.ID)
		}
	}
}

// ── Debug / misc ─────────────────────────────────────────────────────────────

// EnableDebug opens (or creates) logPath and routes dlog output there.
func (d *Daemon) EnableDebug(logPath string) error {
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}
	d.logger = log.New(f, "[daemon] ", log.LstdFlags|log.Lmicroseconds)
	d.logger.Println("debug logging enabled")
	return nil
}

// dlog writes a debug log line when debug mode is active.
func (d *Daemon) dlog(format string, args ...any) {
	if d.logger != nil {
		d.logger.Printf(format, args...)
	}
}

// BroadcastLog is called by the scheduler for log lines.
func (d *Daemon) BroadcastLog(line tasklog.Line) {
	d.Broadcast(scheduler.Event{LogLine: &line})
}

// Sched exposes the scheduler for external state queries.
func (d *Daemon) Sched() *scheduler.Scheduler { return d.sched }

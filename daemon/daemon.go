package daemon

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"shellscheduler/remote"
	"shellscheduler/scheduler"
	"shellscheduler/store"
	"shellscheduler/tasklog"
)

// Daemon listens on a Unix socket and dispatches commands to the scheduler.
// It can also listen on a TCP port (to act as a remote daemon target) and
// connect to other remote daemons as a hub.
type Daemon struct {
	sched    *scheduler.Scheduler
	storage  *store.Store
	sockPath string
	token    string // TCP auth token; empty = no auth required

	mu      sync.Mutex
	clients map[net.Conn]*client

	// hosts: list of configured remote daemons
	hosts    []*store.Host
	remotes  map[string]*remoteConn // hostID → connection
	taskHost map[string]string      // taskID → hostID (for routing commands)
	save     func()
}

type client struct {
	conn net.Conn
	enc  *json.Encoder
}

// remoteConn tracks a connection to a remote daemon.
type remoteConn struct {
	host   *store.Host
	mu     sync.Mutex
	conn   net.Conn
	enc    *json.Encoder
	tasks  []*store.Task // last snapshot from remote, already tagged with HostID
	status string
	msg    string
}

func New(sched *scheduler.Scheduler, storage *store.Store, sockPath string, token string, hosts []*store.Host, save func()) *Daemon {
	if hosts == nil {
		hosts = []*store.Host{}
	}
	d := &Daemon{
		sched:    sched,
		storage:  storage,
		sockPath: sockPath,
		token:    token,
		clients:  make(map[net.Conn]*client),
		hosts:    hosts,
		remotes:  make(map[string]*remoteConn),
		taskHost: make(map[string]string),
		save:     save,
	}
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

	// Connect to all configured remote hosts in the background.
	for _, h := range d.hosts {
		go d.connectRemote(h)
	}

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

	// First message must be Auth (if token is configured).
	if d.token != "" {
		if !sc.Scan() {
			return
		}
		var cmd Cmd
		if err := json.Unmarshal(sc.Bytes(), &cmd); err != nil || cmd.Type != CmdAuth || cmd.Token != d.token {
			_ = enc.Encode(Evt{Type: EvtError, Msg: "authentication failed"})
			return
		}
		_ = enc.Encode(Evt{Type: EvtAuthOK})
	}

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

// ── Command dispatch ──────────────────────────────────────────────────────────

func (d *Daemon) dispatch(conn net.Conn, enc *json.Encoder, cmd Cmd) {
	// Route commands for tasks that already live on a remote daemon.
	skipRouting := cmd.Type == CmdRemoveHost || cmd.Type == CmdInstallHost ||
		cmd.Type == CmdSetHost || cmd.Type == CmdAddHost
	if cmd.ID != "" && !skipRouting {
		d.mu.Lock()
		hostID := d.taskHost[cmd.ID]
		d.mu.Unlock()
		if hostID != "" {
			d.forwardToRemote(hostID, cmd)
			return
		}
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
		})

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
		})

	case CmdAddTask:
		if cmd.Task != nil {
			if cmd.HostID != "" {
				// Route to remote daemon.
				d.forwardToRemote(cmd.HostID, cmd)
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
			d.moveTaskToRemote(t)
			return
		}
		d.sched.CommitTask(cmd.ID)
	case CmdCommitAll:
		d.sched.CommitAll()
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
		d.sched.SetPoolSize(cmd.Size)
	case CmdSetDeps:
		d.sched.SetDeps(cmd.ID, cmd.Deps)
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

	case CmdShutdown:
		d.sched.CancelAll()
		os.Exit(0)
	}
}

// ── Host management ───────────────────────────────────────────────────────────

func (d *Daemon) addHost(h *store.Host) {
	d.mu.Lock()
	// deduplicate by ID
	for _, existing := range d.hosts {
		if existing.ID == h.ID {
			d.mu.Unlock()
			return
		}
	}
	d.hosts = append(d.hosts, h)
	d.mu.Unlock()
	if d.save != nil {
		d.save()
	}
	d.broadcastState()
	go d.connectRemote(h)
}

func (d *Daemon) removeHost(id string) {
	d.mu.Lock()
	for i, h := range d.hosts {
		if h.ID == id {
			d.hosts = append(d.hosts[:i], d.hosts[i+1:]...)
			break
		}
	}
	if rc, ok := d.remotes[id]; ok {
		if rc.conn != nil {
			_ = rc.conn.Close()
		}
		delete(d.remotes, id)
	}
	// Remove task routing entries for this host.
	for taskID, hostID := range d.taskHost {
		if hostID == id {
			delete(d.taskHost, taskID)
		}
	}
	d.mu.Unlock()
	if d.save != nil {
		d.save()
	}
	d.broadcastState()
}

// installHost copies the binary to the remote host and starts the daemon.
func (d *Daemon) installHost(hostID string) {
	d.mu.Lock()
	var h *store.Host
	for _, hh := range d.hosts {
		if hh.ID == hostID {
			h = hh
			break
		}
	}
	d.mu.Unlock()
	if h == nil {
		return
	}

	d.setRemoteStatus(h, HostInstalling, "starting install…")

	err := remote.Install(h, func(msg string) {
		d.setRemoteStatus(h, HostInstalling, msg)
	})
	if err != nil {
		d.setRemoteStatus(h, HostOffline, "install failed: "+err.Error())
		return
	}

	// Connect after successful install.
	d.connectRemote(h)
}

// connectRemote tries to establish a TCP connection to the remote daemon.
func (d *Daemon) connectRemote(h *store.Host) {
	d.setRemoteStatus(h, HostConnecting, "connecting…")

	conn, err := dialRemote(h)
	if err != nil {
		d.setRemoteStatus(h, HostOffline, err.Error())
		return
	}

	rc := &remoteConn{
		host:   h,
		conn:   conn,
		enc:    json.NewEncoder(conn),
		status: HostConnected,
	}

	d.mu.Lock()
	d.remotes[h.ID] = rc
	d.mu.Unlock()

	d.setRemoteStatus(h, HostConnected, "")

	// Subscribe to remote events.
	_ = rc.enc.Encode(Cmd{Type: CmdSubscribe})

	// Read events from the remote daemon.
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	for sc.Scan() {
		var evt Evt
		if err := json.Unmarshal(sc.Bytes(), &evt); err != nil {
			continue
		}
		d.handleRemoteEvt(h, rc, evt)
	}

	// Connection lost.
	d.mu.Lock()
	if cur, ok := d.remotes[h.ID]; ok && cur == rc {
		delete(d.remotes, h.ID)
		// Remove task routing for this host.
		for taskID, hostID := range d.taskHost {
			if hostID == h.ID {
				delete(d.taskHost, taskID)
			}
		}
	}
	d.mu.Unlock()
	d.setRemoteStatus(h, HostOffline, "connection lost")
}

// dialRemote establishes an authenticated TCP connection to the remote daemon.
func dialRemote(h *store.Host) (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", h.TCPAddr(), 8*time.Second)
	if err != nil {
		return nil, err
	}
	enc := json.NewEncoder(conn)
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 4096), 4096)

	// Authenticate if the host has a token.
	if h.Token != "" {
		if err := enc.Encode(Cmd{Type: CmdAuth, Token: h.Token}); err != nil {
			conn.Close()
			return nil, err
		}
		if !sc.Scan() {
			conn.Close()
			return nil, fmt.Errorf("no auth response")
		}
		var resp Evt
		if err := json.Unmarshal(sc.Bytes(), &resp); err != nil || resp.Type != EvtAuthOK {
			conn.Close()
			return nil, fmt.Errorf("authentication rejected")
		}
	}
	return conn, nil
}

// handleRemoteEvt processes an event received from a remote daemon.
func (d *Daemon) handleRemoteEvt(h *store.Host, rc *remoteConn, evt Evt) {
	switch evt.Type {
	case EvtStateSnapshot:
		// Tag all remote tasks with this host's ID and update routing map.
		tagged := make([]*store.Task, len(evt.Tasks))
		d.mu.Lock()
		for i, t := range evt.Tasks {
			cp := *t
			cp.HostID = h.ID
			tagged[i] = &cp
			d.taskHost[t.ID] = h.ID
		}
		rc.tasks = tagged
		d.mu.Unlock()
		d.broadcastState()

	case EvtTaskUpdate:
		if evt.Task != nil {
			d.mu.Lock()
			cp := *evt.Task
			cp.HostID = h.ID
			d.taskHost[evt.Task.ID] = h.ID
			// Update rc.tasks in place.
			found := false
			for i, t := range rc.tasks {
				if t.ID == cp.ID {
					rc.tasks[i] = &cp
					found = true
					break
				}
			}
			if !found {
				rc.tasks = append(rc.tasks, &cp)
			}
			d.mu.Unlock()
			d.broadcastState()
		}

	case EvtLogLine:
		// Forward log lines verbatim to local TUI clients.
		d.mu.Lock()
		for conn, c := range d.clients {
			if err := c.enc.Encode(evt); err != nil {
				delete(d.clients, conn)
			}
		}
		d.mu.Unlock()
	}
}

// moveTaskToRemote sends a local DRAFT task to its target remote daemon,
// then removes it from the local scheduler and commits it remotely.
func (d *Daemon) moveTaskToRemote(t *store.Task) {
	hostID := t.HostID
	// Send the task definition to the remote daemon (without HostID — it's local there).
	taskCopy := *t
	taskCopy.HostID = ""
	taskCopy.Status = store.StatusDraft
	d.forwardToRemote(hostID, Cmd{Type: CmdAddTask, Task: &taskCopy})
	// Commit it on the remote.
	d.forwardToRemote(hostID, Cmd{Type: CmdCommitTask, ID: t.ID})
	// Remove from local scheduler.
	d.sched.RemoveTask(t.ID)
	d.broadcastState()
}

// forwardToRemote sends a command to the appropriate remote daemon connection.
func (d *Daemon) forwardToRemote(hostID string, cmd Cmd) {
	d.mu.Lock()
	rc := d.remotes[hostID]
	d.mu.Unlock()
	if rc == nil {
		return
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	_ = rc.enc.Encode(cmd)
}

// ── Broadcast ─────────────────────────────────────────────────────────────────

// Broadcast sends an event to all subscribed local TUI clients.
func (d *Daemon) Broadcast(ev scheduler.Event) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if ev.LogLine != nil {
		evt := Evt{
			Type:   EvtLogLine,
			TaskID: ev.LogLine.TaskID,
			Stream: ev.LogLine.Stream,
			Line:   ev.LogLine.Text,
		}
		for conn, c := range d.clients {
			if err := c.enc.Encode(evt); err != nil {
				delete(d.clients, conn)
			}
		}
		return
	}

	if ev.Task != nil || ev.PoolSize > 0 {
		tasks, pool := d.sched.Snapshot()
		templates := d.sched.Templates()
		allTasks := d.mergeRemoteTasksLocked(tasks)
		evt := Evt{
			Type:       EvtStateSnapshot,
			Tasks:      allTasks,
			PoolSize:   pool,
			Templates:  templates,
			Hosts:      d.hostsCopyLocked(),
			HostStatus: d.hostStatusMapLocked(),
		}
		for conn, c := range d.clients {
			if err := c.enc.Encode(evt); err != nil {
				delete(d.clients, conn)
			}
		}
	}
}

func (d *Daemon) broadcastState() {
	tasks, pool := d.sched.Snapshot()
	templates := d.sched.Templates()
	d.mu.Lock()
	allTasks := d.mergeRemoteTasksLocked(tasks)
	evt := Evt{
		Type:       EvtStateSnapshot,
		Tasks:      allTasks,
		PoolSize:   pool,
		Templates:  templates,
		Hosts:      d.hostsCopyLocked(),
		HostStatus: d.hostStatusMapLocked(),
	}
	for conn, c := range d.clients {
		if err := c.enc.Encode(evt); err != nil {
			delete(d.clients, conn)
		}
	}
	d.mu.Unlock()
}

func (d *Daemon) setRemoteStatus(h *store.Host, status, msg string) {
	d.mu.Lock()
	if rc, ok := d.remotes[h.ID]; ok {
		rc.status = status
		rc.msg = msg
	} else if status != HostConnected {
		// Create a placeholder entry so status is visible before connection.
		d.remotes[h.ID] = &remoteConn{host: h, status: status, msg: msg}
	}
	d.mu.Unlock()

	// Broadcast a lightweight HostStatus event.
	d.mu.Lock()
	evt := Evt{
		Type:       EvtHostStatus,
		HostID:     h.ID,
		Msg:        msg,
		HostStatus: map[string]string{h.ID: status},
	}
	for conn, c := range d.clients {
		if err := c.enc.Encode(evt); err != nil {
			delete(d.clients, conn)
		}
	}
	d.mu.Unlock()
}

// ── Helpers ───────────────────────────────────────────────────────────────────

// mergeRemoteTasks appends remote tasks to local tasks (requires d.mu NOT held).
func (d *Daemon) mergeRemoteTasks(local []*store.Task) []*store.Task {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.mergeRemoteTasksLocked(local)
}

// mergeRemoteTasksLocked must be called with d.mu held.
func (d *Daemon) mergeRemoteTasksLocked(local []*store.Task) []*store.Task {
	out := make([]*store.Task, len(local))
	copy(out, local)
	for _, rc := range d.remotes {
		if rc.status == HostConnected {
			out = append(out, rc.tasks...)
		}
	}
	return out
}

func (d *Daemon) hostsCopy() []*store.Host {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.hostsCopyLocked()
}

func (d *Daemon) hostsCopyLocked() []*store.Host {
	out := make([]*store.Host, len(d.hosts))
	copy(out, d.hosts)
	return out
}

func (d *Daemon) hostStatusMap() map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.hostStatusMapLocked()
}

func (d *Daemon) hostStatusMapLocked() map[string]string {
	m := make(map[string]string, len(d.remotes))
	for id, rc := range d.remotes {
		m[id] = rc.status
	}
	return m
}

// Hosts returns a copy of the configured hosts list (for persistence).
func (d *Daemon) Hosts() []*store.Host {
	return d.hostsCopy()
}

// BroadcastLog is called by the scheduler for log lines.
func (d *Daemon) BroadcastLog(line tasklog.Line) {
	d.Broadcast(scheduler.Event{LogLine: &line})
}

// Sched exposes the scheduler for external state queries.
func (d *Daemon) Sched() *scheduler.Scheduler { return d.sched }

package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/ZeroCode0c/moonshell/remote"
	"github.com/ZeroCode0c/moonshell/store"
)

// remoteConn tracks a connection to a remote daemon.
type remoteConn struct {
	mu     sync.Mutex
	conn   net.Conn
	enc    *json.Encoder
	tasks  []*store.Task // last snapshot from remote, already tagged with HostID
	status string
	msg    string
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
	d.startConnectRemote(h)
}

func (d *Daemon) removeHost(id string) {
	d.mu.Lock()
	for i, h := range d.hosts {
		if h.ID == id {
			d.hosts = append(d.hosts[:i], d.hosts[i+1:]...)
			break
		}
	}
	// Cancel reconnect loop before closing the connection so the goroutine exits.
	if cancel, ok := d.cancelRemote[id]; ok {
		cancel()
		delete(d.cancelRemote, id)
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

	// Cancel any stale reconnect loop and connect fresh after install.
	d.startConnectRemote(h)
}

// connectRemote maintains a TCP connection to the remote daemon, reconnecting
// with exponential backoff (1s → 30s) until ctx is cancelled.
// Closing the connection (e.g. from removeHost) unblocks the scanner and
// triggers the reconnect loop, which then exits via ctx.Done().
func (d *Daemon) connectRemote(ctx context.Context, h *store.Host) {
	backoff := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		d.setRemoteStatus(h, HostConnecting, "connecting…")
		conn, sc, err := dialRemote(h)
		if err != nil {
			d.dlog("connectRemote %s: %v", h.Alias, err)
			d.setRemoteStatus(h, HostOffline, err.Error())
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second // reset on successful connect

		// startConnectRemote may have cancelled this goroutine while it was
		// blocked inside dialRemote (dial can take up to several seconds).
		// Bail before publishing into d.remotes so a stale connection can't
		// clobber the one the newer goroutine is about to establish.
		if ctx.Err() != nil {
			_ = conn.Close()
			return
		}

		rc := &remoteConn{
			conn:   conn,
			enc:    json.NewEncoder(conn),
			status: HostConnected,
		}
		d.mu.Lock()
		d.remotes[h.ID] = rc
		d.mu.Unlock()

		d.setRemoteStatus(h, HostConnected, "")
		d.dlog("connectRemote %s: connected, subscribing", h.Alias)

		rc.mu.Lock()
		err = rc.enc.Encode(Cmd{Type: CmdSubscribe})
		rc.mu.Unlock()
		if err != nil {
			d.dlog("connectRemote %s: subscribe failed: %v", h.Alias, err)
		}

		// Read events using the SAME scanner returned by dialRemote — its internal
		// buffer may already hold bytes that arrived with the AuthOK response.
		for sc.Scan() {
			var evt Evt
			if err := json.Unmarshal(sc.Bytes(), &evt); err != nil {
				d.dlog("connectRemote %s: unmarshal event: %v", h.Alias, err)
				continue
			}
			d.dlog("connectRemote %s: evt %s", h.Alias, evt.Type)
			d.handleRemoteEvt(h, rc, evt)
		}
		d.dlog("connectRemote %s: scanner stopped: %v", h.Alias, sc.Err())

		// Connection lost — clean up routing state.
		d.mu.Lock()
		if cur, ok := d.remotes[h.ID]; ok && cur == rc {
			delete(d.remotes, h.ID)
			for taskID, hostID := range d.taskHost {
				if hostID == h.ID {
					delete(d.taskHost, taskID)
				}
			}
		}
		d.mu.Unlock()
		d.setRemoteStatus(h, HostOffline, "connection lost")

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

// startConnectRemote cancels any existing reconnect goroutine for h and starts
// a fresh one. Safe to call concurrently.
func (d *Daemon) startConnectRemote(h *store.Host) {
	ctx, cancel := context.WithCancel(context.Background())
	d.mu.Lock()
	if old, ok := d.cancelRemote[h.ID]; ok {
		old()
	}
	d.cancelRemote[h.ID] = cancel
	d.mu.Unlock()
	go d.connectRemote(ctx, h)
}

// dialRemote establishes an authenticated TCP connection to the remote daemon.
// It returns the scanner (not just the conn) so the caller reuses its buffer —
// discarding the scanner would lose any bytes already read beyond the auth line.
func dialRemote(h *store.Host) (net.Conn, *bufio.Scanner, error) {
	conn, err := net.DialTimeout("tcp", h.TCPAddr(), 8*time.Second)
	if err != nil {
		return nil, nil, err
	}

	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)

	// Authenticate if the host has a token.
	if h.Token != "" {
		enc := json.NewEncoder(conn)
		if err := enc.Encode(Cmd{Type: CmdAuth, Token: h.Token}); err != nil {
			conn.Close()
			return nil, nil, err
		}
		if !sc.Scan() {
			conn.Close()
			return nil, nil, fmt.Errorf("no auth response from %s", h.TCPAddr())
		}
		var resp Evt
		if err := json.Unmarshal(sc.Bytes(), &resp); err != nil || resp.Type != EvtAuthOK {
			conn.Close()
			return nil, nil, fmt.Errorf("authentication rejected by %s", h.TCPAddr())
		}
	}
	return conn, sc, nil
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
		d.broadcastEvt(evt)
	}
}

// commitAllRemoteDrafts moves every local DRAFT task with a HostID to its
// remote daemon. Tasks whose remote is offline stay as DRAFT locally, and an
// error is broadcast to the TUI so the user knows why they were skipped.
func (d *Daemon) commitAllRemoteDrafts() {
	tasks, _ := d.sched.Snapshot()
	for _, t := range tasks {
		if t.Status == store.StatusDraft && t.HostID != "" {
			if !d.moveTaskToRemote(t) {
				d.broadcastError(fmt.Sprintf("task %q kept as DRAFT: %s", t.DisplayName(), ErrRemoteOffline))
			}
		}
	}
}

// moveTaskToRemote sends a local DRAFT task to its target remote daemon,
// then removes it from the local scheduler and commits it remotely.
// Returns false if the remote is unreachable — the task stays in the local
// scheduler as DRAFT to prevent data loss.
func (d *Daemon) moveTaskToRemote(t *store.Task) bool {
	hostID := t.HostID
	taskCopy := *t
	taskCopy.HostID = ""
	taskCopy.Status = store.StatusDraft
	if err := d.forward(hostID, Cmd{Type: CmdAddTask, Task: &taskCopy}); err != nil {
		return false
	}
	// If CommitTask fails the task exists on remote as DRAFT — not ideal, but not
	// data loss. The user can commit it there manually.
	_ = d.forward(hostID, Cmd{Type: CmdCommitTask, ID: t.ID})
	d.sched.RemoveTask(t.ID)
	d.broadcastState()
	return true
}

// forwardToRemote sends a command to the appropriate remote daemon connection.
// Returns an error if the host is not connected or the write fails.
func (d *Daemon) forwardToRemote(hostID string, cmd Cmd) error {
	// rc.status is written under d.mu (setRemoteStatus), so it must be read
	// under d.mu too — checking it after releasing the lock would race.
	d.mu.Lock()
	rc := d.remotes[hostID]
	connected := rc != nil && rc.status == HostConnected
	d.mu.Unlock()
	if !connected {
		return fmt.Errorf("host %q: not connected", hostID)
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if err := rc.enc.Encode(cmd); err != nil {
		return fmt.Errorf("host %q: %w", hostID, err)
	}
	return nil
}

func (d *Daemon) setRemoteStatus(h *store.Host, status, msg string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if rc, ok := d.remotes[h.ID]; ok {
		rc.status = status
		rc.msg = msg
	} else if status != HostConnected {
		// Create a placeholder entry so status is visible before connection.
		d.remotes[h.ID] = &remoteConn{status: status, msg: msg}
	}
	d.broadcastLocked(Evt{
		Type:       EvtHostStatus,
		HostID:     h.ID,
		Msg:        msg,
		HostStatus: map[string]string{h.ID: status},
	})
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

func (d *Daemon) hostMsgMap() map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.hostMsgMapLocked()
}

func (d *Daemon) hostStatusMapLocked() map[string]string {
	m := make(map[string]string, len(d.remotes))
	for id, rc := range d.remotes {
		m[id] = rc.status
	}
	return m
}

// hostMsgMapLocked returns each host's last status message (e.g. the reason
// it went offline). Without this, only clients connected at the exact moment
// setRemoteStatus broadcasts learn the message — a client that (re)subscribes
// afterward saw only the bare status. Folding it into the snapshot fixes that.
func (d *Daemon) hostMsgMapLocked() map[string]string {
	m := make(map[string]string, len(d.remotes))
	for id, rc := range d.remotes {
		if rc.msg != "" {
			m[id] = rc.msg
		}
	}
	return m
}

// Hosts returns a copy of the configured hosts list (for persistence).
func (d *Daemon) Hosts() []*store.Host {
	return d.hostsCopy()
}

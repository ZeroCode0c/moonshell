package daemon

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"sync"

	"shellscheduler/scheduler"
	"shellscheduler/store"
	"shellscheduler/tasklog"
)

// Daemon listens on a Unix socket and dispatches commands to the scheduler.
type Daemon struct {
	sched    *scheduler.Scheduler
	storage  *store.Store
	sockPath string

	mu      sync.Mutex
	clients map[net.Conn]*client
}

type client struct {
	conn net.Conn
	enc  *json.Encoder
}

func New(sched *scheduler.Scheduler, storage *store.Store, sockPath string) *Daemon {
	return &Daemon{
		sched:    sched,
		storage:  storage,
		sockPath: sockPath,
		clients:  make(map[net.Conn]*client),
	}
}

// Run starts listening. Blocks until the listener fails.
func (d *Daemon) Run() error {
	_ = os.Remove(d.sockPath)
	ln, err := net.Listen("unix", d.sockPath)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	defer ln.Close()
	defer os.Remove(d.sockPath)

	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		go d.handle(conn)
	}
}

func (d *Daemon) handle(conn net.Conn) {
	defer conn.Close()
	sc := bufio.NewScanner(conn)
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

func (d *Daemon) dispatch(conn net.Conn, enc *json.Encoder, cmd Cmd) {
	switch cmd.Type {
	case CmdSubscribe:
		d.mu.Lock()
		d.clients[conn] = &client{conn: conn, enc: enc}
		d.mu.Unlock()
		// Send current state immediately.
		tasks, pool := d.sched.Snapshot()
		templates := d.sched.Templates()
		_ = enc.Encode(Evt{Type: EvtStateSnapshot, Tasks: tasks, PoolSize: pool, Templates: templates})

	case CmdGetState:
		tasks, pool := d.sched.Snapshot()
		templates := d.sched.Templates()
		_ = enc.Encode(Evt{Type: EvtStateSnapshot, Tasks: tasks, PoolSize: pool, Templates: templates})

	case CmdAddTask:
		if cmd.Task != nil {
			d.sched.AddTask(cmd.Task)
		}

	case CmdCommitTask:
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

	case CmdShutdown:
		d.sched.CancelAll()
		os.Exit(0)
	}
}

// Broadcast sends an event to all subscribed clients.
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

	// For task state changes, send a full state snapshot so clients stay in sync.
	if ev.Task != nil || ev.PoolSize > 0 {
		tasks, pool := d.sched.Snapshot()
		templates := d.sched.Templates()
		evt := Evt{Type: EvtStateSnapshot, Tasks: tasks, PoolSize: pool, Templates: templates}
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
	evt := Evt{Type: EvtStateSnapshot, Tasks: tasks, PoolSize: pool, Templates: templates}
	d.mu.Lock()
	defer d.mu.Unlock()
	for conn, c := range d.clients {
		if err := c.enc.Encode(evt); err != nil {
			delete(d.clients, conn)
		}
	}
}

// BroadcastLog is called by the scheduler for log lines.
func (d *Daemon) BroadcastLog(line tasklog.Line) {
	d.Broadcast(scheduler.Event{LogLine: &line})
}

// Sched exposes the scheduler for external state queries.
func (d *Daemon) Sched() *scheduler.Scheduler { return d.sched }

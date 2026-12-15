package daemon

import (
	"encoding/json"
	"errors"
	"net"
	"testing"

	"github.com/ZeroCode0c/moonshell/scheduler"
	"github.com/ZeroCode0c/moonshell/store"
)

// newTestDaemon wires the scheduler's broadcast callback to the daemon's own
// Broadcast, exactly like cmd/moonshell/main.go does — needed for any test
// that checks whether a scheduler mutation actually reaches subscribed
// clients (see TestDispatch_SetPool_BroadcastsEvenWithNothingQueued).
func newTestDaemon(t *testing.T) (*Daemon, *scheduler.Scheduler) {
	t.Helper()
	var d *Daemon
	sched := scheduler.New(1, t.TempDir(), func(ev scheduler.Event) {
		if d != nil {
			d.Broadcast(ev)
		}
	}, func() {})
	d = New(sched, "", "", nil, func() {})
	return d, sched
}

func TestResolveRoute(t *testing.T) {
	taskHost := map[string]string{"t1": "host-a"}
	cases := []struct {
		name       string
		cmd        Cmd
		wantHostID string
		wantRouted bool
	}{
		{"no id: never routed", Cmd{Type: CmdSetPool}, "", false},
		{"id not in taskHost: local", Cmd{Type: CmdPauseTask, ID: "t2"}, "", false},
		{"id routed to a host", Cmd{Type: CmdPauseTask, ID: "t1"}, "host-a", true},
		{"AddHost always local even with an id", Cmd{Type: CmdAddHost, ID: "t1"}, "", false},
		{"SetHost always local", Cmd{Type: CmdSetHost, ID: "t1"}, "", false},
		{"RemoveHost always local", Cmd{Type: CmdRemoveHost, ID: "t1"}, "", false},
		{"InstallHost always local", Cmd{Type: CmdInstallHost, ID: "t1"}, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hostID, routed := resolveRoute(c.cmd, taskHost)
			if hostID != c.wantHostID || routed != c.wantRouted {
				t.Errorf("resolveRoute() = (%q, %v), want (%q, %v)", hostID, routed, c.wantHostID, c.wantRouted)
			}
		})
	}
}

// TestMoveTaskToRemote_PreservesDraftOnFailure guards the fix for the bug
// where a task with HostID could be silently lost (removed locally, never
// actually landing on the remote) if the remote was unreachable at the
// moment of commit.
func TestMoveTaskToRemote_PreservesDraftOnFailure(t *testing.T) {
	d, sched := newTestDaemon(t)
	d.forward = func(hostID string, cmd Cmd) error {
		return errors.New("remote unreachable")
	}

	tk := &store.Task{ID: "t1", Command: "true", HostID: "host-a"}
	sched.AddTask(tk)

	if ok := d.moveTaskToRemote(tk); ok {
		t.Fatal("moveTaskToRemote() = true, want false when forward fails")
	}
	got := sched.GetTask("t1")
	if got == nil {
		t.Fatal("task was removed from the local scheduler despite the remote being unreachable")
	}
	if got.Status != store.StatusDraft {
		t.Errorf("task.Status = %v, want StatusDraft (preserved for retry)", got.Status)
	}
}

func TestMoveTaskToRemote_RemovesLocalOnSuccess(t *testing.T) {
	d, sched := newTestDaemon(t)
	var sentTypes []string
	d.forward = func(hostID string, cmd Cmd) error {
		sentTypes = append(sentTypes, cmd.Type)
		return nil
	}

	tk := &store.Task{ID: "t1", Command: "true", HostID: "host-a"}
	sched.AddTask(tk)

	if ok := d.moveTaskToRemote(tk); !ok {
		t.Fatal("moveTaskToRemote() = false, want true on success")
	}
	if sched.GetTask("t1") != nil {
		t.Error("task should have been removed from the local scheduler after moving to remote")
	}
	if len(sentTypes) != 2 || sentTypes[0] != CmdAddTask || sentTypes[1] != CmdCommitTask {
		t.Errorf("forward call types = %v, want [%s %s]", sentTypes, CmdAddTask, CmdCommitTask)
	}
}

// TestDispatch_AskpassGet guards the mechanism the askpass helper (see
// sudoctl.go's writeAskpassScript, cmd/moonshell/main.go's runAskpass) relies
// on: sudo's own credential cache can never reach a task's process (the
// daemon has no tty and every task is a fresh process), so tasks fetch the
// password the user gave the TUI from the daemon directly, over the same
// Unix socket, on demand.
func TestDispatch_AskpassGet(t *testing.T) {
	askDaemon := func(t *testing.T, d *Daemon) Evt {
		t.Helper()
		client, server := net.Pipe()
		defer client.Close()
		defer server.Close()

		enc := json.NewEncoder(server)
		done := make(chan struct{})
		go func() {
			d.dispatch(server, enc, Cmd{Type: CmdAskpassGet})
			close(done)
		}()

		var evt Evt
		if err := json.NewDecoder(client).Decode(&evt); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		<-done
		return evt
	}

	t.Run("no password cached yet", func(t *testing.T) {
		d, _ := newTestDaemon(t)
		evt := askDaemon(t, d)
		if evt.Type != EvtError {
			t.Errorf("evt.Type = %q, want %q (nothing authenticated yet)", evt.Type, EvtError)
		}
	})

	t.Run("returns the cached password once authenticated", func(t *testing.T) {
		d, _ := newTestDaemon(t)
		d.sudoMu.Lock()
		d.sudoPassword = "s3cr3t"
		d.sudoMu.Unlock()

		evt := askDaemon(t, d)
		if evt.Type != EvtAskpassPassword || evt.Password != "s3cr3t" {
			t.Errorf("evt = %+v, want {Type: %q, Password: %q}", evt, EvtAskpassPassword, "s3cr3t")
		}
	})

	t.Run("password is gone after the keepalive detects it lapsed", func(t *testing.T) {
		d, _ := newTestDaemon(t)
		d.sudoMu.Lock()
		d.sudoStatus = SudoOK
		d.sudoPassword = "s3cr3t"
		d.sudoMu.Unlock()

		// Simulate what startSudoKeepalive's onFail callback does.
		d.sudoMu.Lock()
		d.sudoStatus = SudoRequired
		d.sudoPassword = ""
		d.sudoMu.Unlock()

		evt := askDaemon(t, d)
		if evt.Type != EvtError {
			t.Errorf("evt.Type = %q, want %q (credential should have been cleared)", evt.Type, EvtError)
		}
	})
}

// TestDispatch_SetPool_BroadcastsEvenWithNothingQueued guards the fix for
// pressing P appearing to do nothing: scheduler.SetPoolSize only calls the
// scheduler's own notify() when the new size actually promotes a QUEUED
// task, so with nothing queued (the common case: just resizing the pool up
// front) no client ever learned the pool size changed. dispatch's CmdSetPool
// case must broadcast unconditionally, like every other global-state (not
// single-task) mutation in the same switch.
func TestDispatch_SetPool_BroadcastsEvenWithNothingQueued(t *testing.T) {
	d, _ := newTestDaemon(t)

	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	enc := json.NewEncoder(server)
	dec := json.NewDecoder(client)

	// Subscribe first so the connection is registered in d.clients — a
	// broadcast only reaches subscribed clients.
	go d.dispatch(server, enc, Cmd{Type: CmdSubscribe})
	var sub Evt
	if err := dec.Decode(&sub); err != nil {
		t.Fatalf("decode Subscribe response: %v", err)
	}
	if sub.Type != EvtStateSnapshot {
		t.Fatalf("Subscribe response type = %q, want %q", sub.Type, EvtStateSnapshot)
	}

	done := make(chan struct{})
	go func() {
		d.dispatch(server, enc, Cmd{Type: CmdSetPool, Size: 7})
		close(done)
	}()

	var updated Evt
	if err := dec.Decode(&updated); err != nil {
		t.Fatalf("decode after SetPool (no broadcast arrived): %v", err)
	}
	<-done

	if updated.Type != EvtStateSnapshot || updated.PoolSize != 7 {
		t.Errorf("evt = %+v, want a StateSnapshot with pool_size=7", updated)
	}
}

// TestHandleTCP_Security guards the hardening done before going public: a TCP
// client must authenticate with the exact token, a daemon without a token
// never accepts TCP clients, and the cached sudo password (CmdAskpassGet) is
// never handed out over TCP even to an authenticated client.
func TestHandleTCP_Security(t *testing.T) {
	roundTrip := func(t *testing.T, d *Daemon, cmds ...Cmd) []Evt {
		t.Helper()
		client, server := net.Pipe()
		done := make(chan struct{})
		go func() { d.handleTCP(server); close(done) }()
		enc := json.NewEncoder(client)
		dec := json.NewDecoder(client)
		var evts []Evt
		for _, c := range cmds {
			if err := enc.Encode(c); err != nil {
				break
			}
			var e Evt
			if err := dec.Decode(&e); err != nil {
				break
			}
			evts = append(evts, e)
		}
		client.Close()
		<-done
		return evts
	}

	t.Run("no token configured: rejected", func(t *testing.T) {
		d, _ := newTestDaemon(t)
		evts := roundTrip(t, d, Cmd{Type: CmdAuth, Token: ""})
		if len(evts) != 1 || evts[0].Type != EvtError {
			t.Fatalf("got %+v, want a single auth error", evts)
		}
		if err := d.RunTCP("127.0.0.1:0"); err == nil {
			t.Fatal("RunTCP without a token must refuse to start")
		}
	})

	t.Run("wrong token: rejected", func(t *testing.T) {
		d, _ := newTestDaemon(t)
		d.token = "right"
		evts := roundTrip(t, d, Cmd{Type: CmdAuth, Token: "wrong"})
		if len(evts) != 1 || evts[0].Type != EvtError {
			t.Fatalf("got %+v, want a single auth error", evts)
		}
	})

	t.Run("askpass refused over TCP", func(t *testing.T) {
		d, _ := newTestDaemon(t)
		d.token = "right"
		d.sudoMu.Lock()
		d.sudoPassword = "s3cr3t"
		d.sudoMu.Unlock()
		evts := roundTrip(t, d, Cmd{Type: CmdAuth, Token: "right"}, Cmd{Type: CmdAskpassGet})
		if len(evts) != 2 || evts[0].Type != EvtAuthOK {
			t.Fatalf("got %+v", evts)
		}
		if evts[1].Type != EvtError || evts[1].Password != "" {
			t.Fatalf("askpass over TCP returned %+v", evts[1])
		}
	})
}

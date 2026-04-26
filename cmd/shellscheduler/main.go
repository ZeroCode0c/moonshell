package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"os/exec"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"shellscheduler/daemon"
	"shellscheduler/scheduler"
	"shellscheduler/store"
	tuipkg "shellscheduler/tui"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "daemon" {
		runDaemon()
		return
	}
	runTUI()
}

func runDaemon() {
	dataDir := store.DataDir()
	logDir := store.LogDir()

	st, err := store.New(dataDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "store:", err)
		os.Exit(1)
	}

	state, err := st.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "load state:", err)
		os.Exit(1)
	}
	if state.PoolSize < 1 {
		state.PoolSize = 2
	}

	// Use a pointer-to-pointer so closures can reference dmn after it's created.
	var schedRef *scheduler.Scheduler

	saveState := func() {
		if schedRef == nil {
			return
		}
		tasks, pool := schedRef.Snapshot()
		templates := schedRef.Templates()
		_ = st.Save(&store.State{Tasks: tasks, PoolSize: pool, Templates: templates})
	}

	var dmnRef *daemon.Daemon
	broadcast := func(ev scheduler.Event) {
		if dmnRef != nil {
			dmnRef.Broadcast(ev)
		}
	}

	sched := scheduler.New(state.PoolSize, logDir, broadcast, saveState)
	sched.LoadTasks(state.Tasks)
	sched.LoadTemplates(state.Templates)
	schedRef = sched

	sockPath := store.SocketPath()
	dmn := daemon.New(sched, st, sockPath)
	dmnRef = dmn

	if err := dmn.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "daemon:", err)
		os.Exit(1)
	}
}

func runTUI() {
	sockPath := store.SocketPath()

	// Start daemon if not running.
	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		if startErr := startDaemon(); startErr != nil {
			fmt.Fprintln(os.Stderr, "could not start daemon:", startErr)
			os.Exit(1)
		}
		// Wait for daemon to be ready.
		for i := 0; i < 20; i++ {
			time.Sleep(100 * time.Millisecond)
			conn, err = net.Dial("unix", sockPath)
			if err == nil {
				break
			}
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "daemon not responding:", err)
			os.Exit(1)
		}
	}

	client := tuipkg.NewClient(conn)
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)

	// Subscribe to events.
	if err := client.Send(daemon.Cmd{Type: daemon.CmdSubscribe}); err != nil {
		fmt.Fprintln(os.Stderr, "subscribe:", err)
		os.Exit(1)
	}

	model := tuipkg.New(client, scanner)
	p := tea.NewProgram(model, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func startDaemon() error {
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	cmd := exec.Command(exe, "daemon")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.Stdin = nil
	return cmd.Start()
}

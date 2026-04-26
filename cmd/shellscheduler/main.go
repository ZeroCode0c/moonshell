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
		runDaemon(os.Args[2:])
		return
	}
	runTUI()
}

func runDaemon(args []string) {
	var tcpPort int
	var token string
	var debug bool

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--tcp-port":
			if i+1 < len(args) {
				i++
				fmt.Sscanf(args[i], "%d", &tcpPort)
			}
		case "--token":
			if i+1 < len(args) {
				i++
				token = args[i]
			}
		case "--debug":
			debug = true
		}
	}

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

	var schedRef *scheduler.Scheduler
	var dmnRef *daemon.Daemon

	saveState := func() {
		if schedRef == nil {
			return
		}
		tasks, pool := schedRef.Snapshot()
		templates := schedRef.Templates()
		hosts := []*store.Host{}
		if dmnRef != nil {
			hosts = dmnRef.Hosts()
		}
		_ = st.Save(&store.State{
			Tasks:     tasks,
			PoolSize:  pool,
			Templates: templates,
			Hosts:     hosts,
		})
	}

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
	dmn := daemon.New(sched, st, sockPath, token, state.Hosts, saveState)
	dmnRef = dmn

	if debug {
		logPath := store.DataDir() + "/daemon.log"
		if err := dmn.EnableDebug(logPath); err != nil {
			fmt.Fprintln(os.Stderr, "debug log:", err)
		} else {
			fmt.Fprintln(os.Stderr, "debug log:", logPath)
		}
	}

	// Start TCP listener if a port was specified.
	if tcpPort > 0 {
		addr := fmt.Sprintf(":%d", tcpPort)
		go func() {
			if err := dmn.RunTCP(addr); err != nil {
				fmt.Fprintln(os.Stderr, "tcp listener:", err)
			}
		}()
	}

	if err := dmn.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "daemon:", err)
		os.Exit(1)
	}
}

func runTUI() {
	sockPath := store.SocketPath()

	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		if startErr := startDaemon(); startErr != nil {
			fmt.Fprintln(os.Stderr, "could not start daemon:", startErr)
			os.Exit(1)
		}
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

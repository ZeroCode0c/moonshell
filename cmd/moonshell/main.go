// Command moonshell is a terminal UI to queue, chain and watch long shell
// commands with real progress, speed and ETA. Tasks run in a background
// daemon (`moonshell daemon`), so the TUI can be closed and reopened at any
// time. Run `moonshell help` for usage.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ZeroCode0c/moonshell/daemon"
	"github.com/ZeroCode0c/moonshell/i18n"
	"github.com/ZeroCode0c/moonshell/scheduler"
	"github.com/ZeroCode0c/moonshell/store"
	tuipkg "github.com/ZeroCode0c/moonshell/tui"
)

// version is set at build time with -ldflags "-X main.version=v1.2.3"
// (see Makefile and .goreleaser.yaml); `go install …@vX` builds fall back to
// the module version recorded in the binary.
var version = "dev"

func main() {
	i18n.Init()

	// --no-lang-prompt skips the first-run language question (handy in
	// scripts); like in rpl it is accepted anywhere on the command line.
	args, noPrompt := stripFlag(os.Args[1:], "--no-lang-prompt")

	if len(args) > 0 {
		switch args[0] {
		case "daemon":
			runDaemon(args[1:])
			return
		case "askpass":
			runAskpass()
			return
		case "lang":
			os.Exit(runLang(args[1:]))
		case "version", "--version", "-v":
			fmt.Println("moonshell", buildVersion())
			return
		case "help", "--help", "-h":
			printUsage(os.Stdout)
			return
		default:
			fmt.Fprintln(os.Stderr, i18n.T("cli.unknown_command", "cmd", args[0]))
			os.Exit(2)
		}
	}
	if !noPrompt && i18n.NeedsFirstRunPrompt() {
		i18n.FirstRunPrompt(os.Stdin, os.Stderr)
	}
	runTUI()
}

func stripFlag(args []string, flag string) ([]string, bool) {
	out := args[:0:0]
	found := false
	for _, a := range args {
		if a == flag {
			found = true
			continue
		}
		out = append(out, a)
	}
	return out, found
}

func buildVersion() string {
	if version != "dev" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return version
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, i18n.T("cli.usage",
		"datadir", store.DataDir(),
		"langs", strings.Join(i18n.Available(), ", "),
		"config", i18n.ConfigFile()))
}

// runLang implements `moonshell lang [CODE | --reset]`: show the language
// and where it comes from, save a new one, or forget the saved one.
func runLang(args []string) int {
	names := i18n.Names()
	if len(args) > 0 {
		switch args[0] {
		case "--reset":
			if err := i18n.Reset(); err != nil {
				fmt.Fprintln(os.Stderr, i18n.T("lang.save_failed", "err", err))
				return 1
			}
			fmt.Fprintln(os.Stderr, i18n.T("lang.reset_done"))
			return 0
		default:
			code := i18n.Match(args[0])
			if code == "" {
				fmt.Fprintln(os.Stderr, i18n.T("lang.unknown", "code", args[0], "list", strings.Join(i18n.Available(), ", ")))
				return 2
			}
			if err := i18n.Save(code); err != nil {
				fmt.Fprintln(os.Stderr, i18n.T("lang.save_failed", "err", err))
				return 1
			}
			i18n.SetLang(code)
			fmt.Fprintln(os.Stderr, i18n.T("lang.saved", "name", names[code], "path", i18n.ConfigFile()))
			if env := os.Getenv("MOONSHELL_LANG"); env != "" {
				fmt.Fprintln(os.Stderr, i18n.T("lang.env_overrides", "code", env))
			}
			return 0
		}
	}
	code, src := i18n.Resolve(os.Getenv)
	fmt.Println(i18n.T("lang.current", "name", names[code], "code", code,
		"source", i18n.T("lang.src_"+string(src), "path", i18n.ConfigFile())))
	codes := i18n.Available()
	list := make([]string, len(codes))
	for i, c := range codes {
		list[i] = c + " (" + names[c] + ")"
	}
	fmt.Println(i18n.T("lang.available", "list", strings.Join(list, ", ")))
	fmt.Println(i18n.T("lang.how"))
	return 0
}

// runAskpass is invoked by the SUDO_ASKPASS helper script (written by
// daemon.writeAskpassScript, pointed at by every task's environment — see
// exec.Run) when a task's `sudo` has no terminal to prompt on. It fetches
// the currently-cached password from the running daemon over the Unix
// socket and prints exactly that to stdout, which is what sudo expects from
// an askpass program. Exits non-zero with nothing on stdout if the daemon
// isn't reachable or has no password cached (never authenticated via the
// TUI, or the timestamp already lapsed) — sudo then reports its own
// "no password was provided" failure rather than hanging.
func runAskpass() {
	conn, err := net.Dial("unix", store.SocketPath())
	if err != nil {
		os.Exit(1)
	}
	defer conn.Close()

	if err := json.NewEncoder(conn).Encode(daemon.Cmd{Type: daemon.CmdAskpassGet}); err != nil {
		os.Exit(1)
	}

	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64*1024), 64*1024)
	if !sc.Scan() {
		os.Exit(1)
	}
	var evt daemon.Evt
	if err := json.Unmarshal(sc.Bytes(), &evt); err != nil || evt.Type != daemon.EvtAskpassPassword || evt.Password == "" {
		os.Exit(1)
	}
	fmt.Print(evt.Password)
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
	// Prefer MOONSHELL_TOKEN over --token when set: the remote install flow
	// passes the token via env var so it doesn't end up visible in `ps aux`
	// or shell history on the remote host.
	if token == "" {
		token = os.Getenv("MOONSHELL_TOKEN")
	}
	if tcpPort > 0 && token == "" {
		fmt.Fprintln(os.Stderr, i18n.T("cli.tcp_needs_token"))
		os.Exit(2)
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
	dmn := daemon.New(sched, sockPath, token, state.Hosts, saveState)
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
			fmt.Fprintln(os.Stderr, i18n.T("cli.start_daemon_failed"), startErr)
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
			fmt.Fprintln(os.Stderr, i18n.T("cli.daemon_not_responding"), err)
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

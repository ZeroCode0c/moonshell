package remote

import (
	"fmt"
	"net"
	"os"
	"path"
	"time"

	"shellscheduler/store"
)

// DaemonRunning returns true if the remote daemon is accepting TCP connections.
func DaemonRunning(h *store.Host) bool {
	conn, err := net.DialTimeout("tcp", h.TCPAddr(), 3*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// Install copies the local binary to the remote host and starts the daemon.
// It reports progress via the provided callback (called with short status messages).
func Install(h *store.Host, progress func(string)) error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("cannot locate own binary: %w", err)
	}

	installPath := h.InstallPath
	if installPath == "" {
		installPath = "~/.local/bin/shellscheduler"
	}

	dir := path.Dir(installPath)

	progress("verifying SSH access…")
	if !CanSSH(h.SSHAddr) {
		return fmt.Errorf("SSH connection to %s failed (check key / known_hosts)", h.SSHAddr)
	}

	progress(fmt.Sprintf("creating %s…", dir))
	if out, err := RunCmd(h.SSHAddr, "mkdir -p "+dir); err != nil {
		return fmt.Errorf("mkdir %s: %s", dir, out)
	}

	progress("copying binary…")
	if err := CopyFile(h.SSHAddr, self, installPath); err != nil {
		return fmt.Errorf("copy binary: %w", err)
	}

	progress("starting daemon…")
	startCmd := fmt.Sprintf(
		"chmod +x %s && nohup %s daemon --tcp-port %d --token %s > /tmp/shellscheduler.log 2>&1 &",
		installPath, installPath, h.EffectivePort(), h.Token,
	)
	if out, err := RunCmd(h.SSHAddr, startCmd); err != nil {
		return fmt.Errorf("start daemon: %s: %w", out, err)
	}

	progress("waiting for daemon to come up…")
	if err := WaitPort(h.TCPAddr(), 12*time.Second); err != nil {
		return fmt.Errorf("daemon did not start: %w", err)
	}

	return nil
}

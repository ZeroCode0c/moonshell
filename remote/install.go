package remote

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"moonshell/store"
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
// It cross-compiles for the remote architecture so the binary always runs.
func Install(h *store.Host, progress func(string)) error {
	installPath := h.InstallPath
	if installPath == "" {
		installPath = "~/.local/bin/moonshell"
	}
	dir := filepath.Dir(installPath)

	progress("verifying SSH access…")
	if !CanSSH(h.SSHAddr) {
		return fmt.Errorf("SSH connection to %s failed (check key / known_hosts)", h.SSHAddr)
	}

	progress("detecting remote architecture…")
	goos, goarch, err := detectRemoteArch(h.SSHAddr)
	if err != nil {
		return fmt.Errorf("detect arch: %w", err)
	}

	progress(fmt.Sprintf("building for %s/%s…", goos, goarch))
	binPath, tmp, err := buildForTarget(goos, goarch)
	if err != nil {
		return fmt.Errorf("cross-compile: %w", err)
	}
	if tmp {
		defer os.Remove(binPath)
	}

	progress(fmt.Sprintf("creating %s…", dir))
	if out, err := RunCmd(h.SSHAddr, "mkdir -p "+dir); err != nil {
		return fmt.Errorf("mkdir %s: %s", dir, out)
	}

	progress("copying binary…")
	if err := CopyFile(h.SSHAddr, binPath, installPath); err != nil {
		return fmt.Errorf("copy binary: %w", err)
	}

	progress("starting daemon…")
	startCmd := fmt.Sprintf(
		"chmod +x %s && nohup %s daemon --tcp-port %d --token %s > /tmp/moonshell.log 2>&1 &",
		installPath, installPath, h.EffectivePort(), h.Token,
	)
	if out, err := RunCmd(h.SSHAddr, startCmd); err != nil {
		return fmt.Errorf("start daemon: %s: %w", out, err)
	}

	progress("waiting for daemon to come up…")
	if err := WaitPort(h.TCPAddr(), 15*time.Second); err != nil {
		// Fetch remote log for a better error message.
		log, _ := RunCmd(h.SSHAddr, "tail -5 /tmp/moonshell.log 2>/dev/null")
		if strings.TrimSpace(log) != "" {
			return fmt.Errorf("daemon did not start:\n%s", strings.TrimSpace(log))
		}
		return fmt.Errorf("daemon did not start: %w", err)
	}

	return nil
}

// detectRemoteArch returns the GOOS and GOARCH for the remote host.
func detectRemoteArch(sshAddr string) (string, string, error) {
	out, err := RunCmd(sshAddr, "uname -sm")
	if err != nil {
		return "", "", fmt.Errorf("uname failed: %w", err)
	}
	parts := strings.Fields(strings.TrimSpace(out))
	if len(parts) != 2 {
		return "", "", fmt.Errorf("unexpected uname output: %q", out)
	}
	goos := strings.ToLower(parts[0])
	goarch := unameToGoarch(parts[1])
	return goos, goarch, nil
}

func unameToGoarch(uname string) string {
	switch uname {
	case "x86_64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	case "armv7l", "armv6l":
		return "arm"
	case "i686", "i386":
		return "386"
	case "riscv64":
		return "riscv64"
	default:
		return "amd64"
	}
}

// buildForTarget cross-compiles the binary for the given GOOS/GOARCH.
// Returns the binary path and whether it's a temp file (caller must delete).
// Falls back to the running binary if source is not found.
func buildForTarget(goos, goarch string) (path string, isTemp bool, err error) {
	srcRoot, err := findSourceRoot()
	if err != nil {
		// No source available — copy the running binary as a last resort.
		self, selfErr := os.Executable()
		if selfErr != nil {
			return "", false, fmt.Errorf("no source found and cannot locate executable: %w", selfErr)
		}
		return self, false, nil
	}

	tmp, err := os.CreateTemp("", "moonshell-remote-*")
	if err != nil {
		return "", false, err
	}
	tmp.Close()

	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", tmp.Name(), "./cmd/moonshell/")
	cmd.Dir = srcRoot
	cmd.Env = append(os.Environ(),
		"CGO_ENABLED=0",
		"GOOS="+goos,
		"GOARCH="+goarch,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		os.Remove(tmp.Name())
		return "", false, fmt.Errorf("go build: %s", strings.TrimSpace(string(out)))
	}
	return tmp.Name(), true, nil
}

// findSourceRoot walks up from the executable looking for go.mod.
func findSourceRoot() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	// Resolve symlinks (e.g. Nix store paths).
	exe, _ = filepath.EvalSymlinks(exe)
	dir := filepath.Dir(exe)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("go.mod not found above %s", filepath.Dir(exe))
}

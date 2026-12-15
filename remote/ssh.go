// Package remote provides SSH primitives for deploying and connecting to
// remote moonshell daemons. It delegates to the system ssh/scp binaries,
// so user keys, known_hosts, and ~/.ssh/config are respected automatically.
package remote

import (
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"
)

// RunCmd executes a shell command on the remote host and returns combined output.
func RunCmd(sshAddr, command string) (string, error) {
	args := buildSSHArgs(sshAddr)
	args = append(args, command)
	out, err := exec.Command("ssh", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// CopyFile copies localPath to remotePath on the host using scp.
func CopyFile(sshAddr, localPath, remotePath string) error {
	user, host, sshPort := splitAddr(sshAddr)
	target := host + ":" + remotePath
	if user != "" {
		target = user + "@" + target
	}
	args := append([]string{"-q"}, baseSSHOpts()...)
	if sshPort != "" {
		args = append(args, "-P", sshPort)
	}
	args = append(args, localPath, target)
	out, err := exec.Command("scp", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

// WaitPort polls addr until a TCP connection succeeds or timeout elapses.
func WaitPort(addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err == nil {
			conn.Close()
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("timeout waiting for %s to accept connections", addr)
}

// CanSSH checks whether SSH to the host is functional (non-interactive).
func CanSSH(sshAddr string) bool {
	args := buildSSHArgs(sshAddr)
	args = append(args, "true")
	return exec.Command("ssh", args...).Run() == nil
}

// baseSSHOpts returns the -o flags shared by ssh and scp invocations. Kept
// separate from buildSSHArgs because scp's port flag (-P) differs from ssh's
// (-p), so the two callers can't fully share argument-building.
func baseSSHOpts() []string {
	return []string{
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=8",
	}
}

// buildSSHArgs returns common ssh flags used for scripted (non-interactive) connections.
func buildSSHArgs(sshAddr string) []string {
	user, host, sshPort := splitAddr(sshAddr)
	args := baseSSHOpts()
	if sshPort != "" {
		args = append(args, "-p", sshPort)
	}
	dest := host
	if user != "" {
		dest = user + "@" + host
	}
	return append(args, dest)
}

// splitAddr parses "user@host", "user@host:sshport", or plain "host".
func splitAddr(addr string) (user, host, sshPort string) {
	if at := strings.LastIndex(addr, "@"); at >= 0 {
		user = addr[:at]
		addr = addr[at+1:]
	}
	if colon := strings.LastIndex(addr, ":"); colon >= 0 {
		host = addr[:colon]
		sshPort = addr[colon+1:]
	} else {
		host = addr
	}
	return
}

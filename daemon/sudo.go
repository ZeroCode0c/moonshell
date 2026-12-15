package daemon

import (
	"os"
	"os/exec"
	"strings"
	"time"
)

// checkSudo probes whether the sudo credential cache is active (non-interactive).
// Returns SudoOK, SudoRequired, or SudoUnavailable.
func checkSudo() string {
	cmd := exec.Command("sudo", "-v", "-n")
	// Force English output: classifySudoOutput matches sudo's message text,
	// which is locale-dependent — without this, a non-English locale would
	// misclassify SudoRequired as SudoUnavailable.
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	return classifySudoOutput(out, err)
}

// classifySudoOutput is the pure decision logic behind checkSudo, split out
// so it can be unit tested with fixture output instead of a real sudo binary.
func classifySudoOutput(out []byte, err error) string {
	if err == nil {
		return SudoOK
	}
	s := strings.ToLower(string(out))
	if strings.Contains(s, "password") || strings.Contains(s, "no tty") ||
		strings.Contains(s, "a terminal") {
		return SudoRequired
	}
	// "sudo: command not found", "not in sudoers", etc.
	return SudoUnavailable
}

// authSudo authenticates using password via sudo -S -v (read from stdin,
// validate/refresh timestamp). Does not require a TTY.
func authSudo(password string) error {
	cmd := exec.Command("sudo", "-S", "-v")
	cmd.Stdin = strings.NewReader(password + "\n")
	return cmd.Run()
}

// keepSudoAlive refreshes the sudo timestamp every interval until done is
// closed. onFail is called (with the daemon's current goroutine, not a fresh
// one) whenever a refresh fails, so the caller can flip sudoStatus back and
// broadcast it instead of leaving clients believing sudo is still OK while
// the timestamp has actually lapsed.
func keepSudoAlive(interval time.Duration, done <-chan struct{}, onFail func()) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			if err := exec.Command("sudo", "-v", "-n").Run(); err != nil && onFail != nil {
				onFail()
			}
		}
	}
}

package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/ZeroCode0c/moonshell/store"
)

// This file orchestrates sudo status/keepalive at the daemon level (broadcast
// to clients, state tracking). The raw sudo exec wrappers it calls
// (checkSudo, authSudo, keepSudoAlive) live in sudo.go.

// checkSudoAsync runs the sudo probe in the background and broadcasts the result.
func (d *Daemon) checkSudoAsync() {
	status := checkSudo()
	d.dlog("sudo status: %s", status)
	d.sudoMu.Lock()
	d.sudoStatus = status
	d.sudoMu.Unlock()
	d.broadcastSudoStatus(status)
	if status == SudoOK {
		d.startSudoKeepalive()
	}
}

// handleSudoAuth authenticates with the given password and broadcasts the
// result. On success the password is kept in memory (see sudoPassword's doc
// comment on Daemon) so the askpass helper can hand it to tasks that need
// sudo — sudo's own ticket cache never reaches them otherwise.
func (d *Daemon) handleSudoAuth(password string) {
	if err := authSudo(password); err != nil {
		d.dlog("sudo auth failed: %v", err)
		d.sudoMu.Lock()
		d.sudoStatus = SudoFailed
		d.sudoPassword = ""
		d.sudoMu.Unlock()
		d.broadcastSudoStatus(SudoFailed)
		return
	}
	d.dlog("sudo auth OK")
	d.sudoMu.Lock()
	d.sudoStatus = SudoOK
	d.sudoPassword = password
	d.sudoMu.Unlock()
	d.broadcastSudoStatus(SudoOK)
	d.startSudoKeepalive()
}

// startSudoKeepalive stops any running keepalive and starts a fresh one.
func (d *Daemon) startSudoKeepalive() {
	d.sudoMu.Lock()
	if d.sudoDone != nil {
		close(d.sudoDone)
	}
	done := make(chan struct{})
	d.sudoDone = done
	d.sudoMu.Unlock()
	go keepSudoAlive(4*time.Minute, done, func() {
		d.sudoMu.Lock()
		d.sudoStatus = SudoRequired
		d.sudoPassword = ""
		d.sudoMu.Unlock()
		d.broadcastSudoStatus(SudoRequired)
	})
}

// broadcastSudoStatus sends a SudoStatus event to all subscribed local clients.
func (d *Daemon) broadcastSudoStatus(status string) {
	d.broadcastEvt(Evt{Type: EvtSudoStatus, SudoStatus: status})
}

// writeAskpassScript (re)writes the SUDO_ASKPASS helper every task's
// environment points at (see exec.Run). It's a tiny wrapper — not the
// moonshell binary itself — because sudo invokes $SUDO_ASKPASS directly
// (execve, no shell involved) with the password prompt as argv[1], leaving
// no room for us to also pass an "askpass" subcommand; the script absorbs
// that and always execs `<this binary> askpass` regardless of sudo's argv.
// Regenerated on every daemon startup so it keeps pointing at the correct
// binary even after e.g. a NixOS rebuild moves it to a new store path.
func (d *Daemon) writeAskpassScript() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path := store.AskpassScriptPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	script := fmt.Sprintf("#!/bin/sh\nexec %q askpass\n", exe)
	return os.WriteFile(path, []byte(script), 0700)
}

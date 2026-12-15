package tui

import (
	cryptorand "crypto/rand"
	"encoding/hex"
	"fmt"
	"math/rand"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/ZeroCode0c/moonshell/daemon"
	"github.com/ZeroCode0c/moonshell/i18n"
	"github.com/ZeroCode0c/moonshell/store"
	"github.com/ZeroCode0c/moonshell/tuikit/layout"
)

// hostStatusDot renders a host's connection status as a single glyph. Shared
// by setupAddHostPicker, setupChangeHostPicker, and renderHeader.
func hostStatusDot(status string) string {
	switch status {
	case daemon.HostConnected:
		return "●"
	case daemon.HostInstalling, daemon.HostConnecting:
		return "◌"
	default:
		return "○"
	}
}

// hostAlias returns the display alias for a hostID (or "local" for empty).
func (m Model) hostAlias(hostID string) string {
	if hostID == "" {
		return i18n.T("host.local")
	}
	for _, h := range m.hosts {
		if h.ID == hostID {
			return h.Alias
		}
	}
	return hostID
}

// ── Host add modes ────────────────────────────────────────────────────────────

func (m Model) updateHostAlias(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Confirm):
		alias := strings.TrimSpace(m.cmdInput.Value())
		if alias == "" {
			m.mode = modeNormal
			m.cmdInput.Blur()
			return m, nil
		}
		m.pendingHost.Alias = alias
		m.cmdInput.SetValue("")
		m.cmdInput.Placeholder = i18n.T("placeholder.ssh_addr")
		m.mode = modeHostSSHAddr
		return m, m.cmdInput.Focus()
	case key.Matches(msg, keys.Escape):
		m.pendingHost = nil
		m.mode = modeNormal
		m.cmdInput.Blur()
		return m, nil
	}
	var cmd tea.Cmd
	m.cmdInput, cmd = m.cmdInput.Update(msg)
	return m, cmd
}

func (m Model) updateHostSSHAddr(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Confirm):
		addr := strings.TrimSpace(m.cmdInput.Value())
		m.cmdInput.Blur()
		m.cmdInput.Placeholder = i18n.T("placeholder.command")
		if addr == "" || m.pendingHost == nil {
			m.pendingHost = nil
			m.mode = modeNormal
			return m, nil
		}
		m.pendingHost.SSHAddr = addr
		h := m.pendingHost
		m.pendingHost = nil
		m.mode = modeNormal
		_ = m.client.Send(daemon.Cmd{Type: daemon.CmdAddHost, Host: h})
		return m, nil
	case key.Matches(msg, keys.Escape):
		m.pendingHost = nil
		m.mode = modeNormal
		m.cmdInput.Blur()
		m.cmdInput.Placeholder = i18n.T("placeholder.command")
		return m, nil
	}
	var cmd tea.Cmd
	m.cmdInput, cmd = m.cmdInput.Update(msg)
	return m, cmd
}

// ── Host picker (used after add and in edit modal) ────────────────────────────

// setupAddHostPicker shows a picker to choose where the pending task runs.
// All onSelect closures use the *Model parameter (current Bubbletea state),
// not the receiver — this avoids stale-pointer issues with value-copied models.
func (m *Model) setupAddHostPicker() {
	items := make([]choiceItem, 0, len(m.hosts)+2)

	// Local is always available.
	items = append(items, choiceItem{
		Key:   "l",
		Label: i18n.T("host.local"),
		onSelect: func(m *Model) tea.Cmd {
			task := m.pendingAddTask
			m.pendingAddTask = nil
			m.mode = modeNormal
			if task != nil {
				_ = m.client.Send(daemon.Cmd{Type: daemon.CmdAddTask, Task: task})
			}
			return nil
		},
	})

	for i, h := range m.hosts {
		hostID := h.ID
		label := hostStatusDot(m.hostStatus[h.ID]) + " " + h.Alias
		if h.SSHAddr != "" {
			label += "  (" + h.SSHAddr + ")"
		}
		items = append(items, choiceItem{
			Key:   fmt.Sprintf("%d", (i+1)%10),
			Label: label,
			onSelect: func(m *Model) tea.Cmd {
				task := m.pendingAddTask
				m.pendingAddTask = nil
				m.mode = modeNormal
				if task != nil {
					task.HostID = hostID
					task.WorkDir = "" // remote daemon uses its own CWD
					_ = m.client.Send(daemon.Cmd{Type: daemon.CmdAddTask, Task: task, HostID: hostID})
				}
				return nil
			},
		})
	}

	cmdLabel := ""
	if m.pendingAddTask != nil {
		cmdLabel = layout.Truncate(m.pendingAddTask.Command, 40)
	}
	m.choiceTitle = i18n.T("host.run_on", "cmd", cmdLabel)
	m.choiceHostPicker = true
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceOnEsc = func(m *Model) tea.Cmd {
		m.pendingAddTask = nil
		m.mode = modeAdd
		return m.cmdInput.Focus()
	}
	m.choiceItems = items
	m.choiceCursor = firstSelectable(items)
	m.modalRefresh = func(m *Model) { m.setupAddHostPicker() }
	m.mode = modeChoice
}

// setupChangeHostPicker opens a picker to change the host of an existing DRAFT task.
func (m *Model) setupChangeHostPicker(taskID string) {
	items := make([]choiceItem, 0, len(m.hosts)+2)

	// setHost returns a tea.Cmd sending SetHost via the *Model parameter
	// passed to onSelect (not the receiver above) — Bubbletea copies Model
	// by value, so a closure capturing the receiver would work today only
	// because Client happens to be a pointer field; using the parameter
	// keeps this seam correct even if that ever changes.
	setHost := func(m *Model, hostID string) tea.Cmd {
		return func() tea.Msg {
			_ = m.client.Send(daemon.Cmd{Type: daemon.CmdSetHost, ID: taskID, HostID: hostID})
			return nil
		}
	}

	items = append(items, choiceItem{
		Key:   "l",
		Label: i18n.T("host.local"),
		onSelect: func(m *Model) tea.Cmd {
			m.mode = modeNormal
			return setHost(m, "")
		},
	})

	for i, h := range m.hosts {
		host := h
		items = append(items, choiceItem{
			Key:   fmt.Sprintf("%d", (i+1)%10),
			Label: hostStatusDot(m.hostStatus[h.ID]) + " " + host.Alias + "  (" + host.SSHAddr + ")",
			onSelect: func(m *Model) tea.Cmd {
				m.mode = modeNormal
				return setHost(m, host.ID)
			},
		})
	}

	m.choiceTitle = i18n.T("host.change")
	m.choiceHostPicker = true
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceOnEsc = func(m *Model) tea.Cmd {
		m.setupEditModal()
		return nil
	}
	m.choiceItems = items
	m.choiceCursor = firstSelectable(items)
	m.modalRefresh = func(m *Model) { m.setupChangeHostPicker(taskID) }
	m.mode = modeChoice
}

// ── Host Manager ──────────────────────────────────────────────────────────────

func (m *Model) setupHostManager() {
	items := make([]choiceItem, 0, len(m.hosts)+4)

	if len(m.hosts) > 0 {
		items = append(items, hdr(layout.PadRight(i18n.T("col.alias"), 12)+"  "+layout.PadRight(i18n.T("col.ssh_address"), 22)+"  "+i18n.T("col.status")))
	}

	for i, h := range m.hosts {
		host := h
		status := m.hostStatus[h.ID]
		if status == "" {
			status = "unknown"
		}
		status = i18n.T("hoststatus." + status)
		aliasField := layout.Truncate(h.Alias, 12)
		addrField := layout.Truncate(h.SSHAddr, 22)
		items = append(items, choiceItem{
			Key:   fmt.Sprintf("%d", (i+1)%10),
			Label: fmt.Sprintf("%-12s  %-22s  %s", aliasField, addrField, status),
			onSelect: func(m *Model) tea.Cmd {
				m.setupHostActions(host)
				return nil
			},
		})
	}

	items = append(items, sep())
	items = append(items, choiceItem{
		Key:   "a",
		Label: i18n.T("host.add"),
		onSelect: func(m *Model) tea.Cmd {
			m.pendingHost = &store.Host{
				ID:         newHostID(),
				DaemonPort: store.DefaultDaemonPort,
				Token:      newToken(),
			}
			m.cmdInput.SetValue("")
			m.cmdInput.Placeholder = i18n.T("placeholder.host_alias")
			m.mode = modeHostAlias
			return m.cmdInput.Focus()
		},
	})
	items = append(items, choiceItem{
		Key:   "q",
		Label: i18n.T("common.close"),
		onSelect: func(m *Model) tea.Cmd {
			m.mode = modeNormal
			return nil
		},
	})

	m.choiceTitle = i18n.T("host.manager_title", "n", len(m.hosts))
	m.choiceHostPicker = false
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceOnEsc = nil
	m.choiceItems = items
	m.choiceCursor = firstSelectable(items)
	m.modalRefresh = func(m *Model) { m.setupHostManager() }
	m.mode = modeChoice
}

func (m *Model) setupHostActions(h *store.Host) {
	status := m.hostStatus[h.ID]
	m.choiceOnEsc = func(m *Model) tea.Cmd {
		m.setupHostManager()
		return nil
	}
	m.choiceTitle = h.Alias + "  (" + h.SSHAddr + ")"
	m.choiceHostPicker = false
	m.choiceInfo = nil
	m.choiceDanger = false
	m.choiceCursor = 0

	items := []choiceItem{}

	if status == daemon.HostOffline || status == "" || status == "unknown" {
		items = append(items, choiceItem{
			Key:   "i",
			Label: i18n.T("host.install"),
			onSelect: func(m *Model) tea.Cmd {
				m.installHostAlias = h.Alias
				m.installMsg = i18n.T("host.starting")
				m.mode = modeInstalling
				_ = m.client.Send(daemon.Cmd{Type: daemon.CmdInstallHost, ID: h.ID})
				return nil
			},
		})
		items = append(items, choiceItem{
			Key:   "r",
			Label: i18n.T("host.retry"),
			onSelect: func(m *Model) tea.Cmd {
				_ = m.client.Send(daemon.Cmd{Type: daemon.CmdInstallHost, ID: h.ID})
				m.mode = modeNormal
				return nil
			},
		})
	}

	items = append(items, choiceItem{
		Key:    "d",
		Label:  i18n.T("host.remove"),
		Danger: true,
		onSelect: func(m *Model) tea.Cmd {
			_ = m.client.Send(daemon.Cmd{Type: daemon.CmdRemoveHost, ID: h.ID})
			for i, hh := range m.hosts {
				if hh.ID == h.ID {
					m.hosts = append(m.hosts[:i], m.hosts[i+1:]...)
					break
				}
			}
			m.setupHostManager()
			return nil
		},
	})
	items = append(items, sep())
	items = append(items, choiceItem{
		Key:   "q",
		Label: i18n.T("common.back"),
		onSelect: func(m *Model) tea.Cmd {
			m.setupHostManager()
			return nil
		},
	})

	m.choiceItems = items
	m.mode = modeChoice
}

// newToken returns a 256-bit random hex token for authenticating to a
// remote daemon. It must come from crypto/rand: it is the only thing
// standing between the TCP port and remote command execution.
func newToken() string {
	b := make([]byte, 32)
	if _, err := cryptorand.Read(b); err != nil {
		panic("crypto/rand: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// newHostID generates a random 8-char identifier for a new host (not secret).
func newHostID() string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 8)
	for i := range b {
		b[i] = chars[rand.Intn(len(chars))]
	}
	return string(b)
}

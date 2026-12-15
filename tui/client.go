package tui

import (
	"bufio"
	"encoding/json"
	"net"

	"github.com/ZeroCode0c/moonshell/daemon"
	tea "github.com/charmbracelet/bubbletea"
)

// evtMsg wraps a daemon event as a Bubbletea message.
type evtMsg daemon.Evt

// connClosedMsg signals that the daemon connection is permanently gone (EOF
// or read error) — distinct from evtMsg so Update can stop re-arming
// WaitForEvent instead of busy-looping on a dead scanner (sc.Scan() returns
// false immediately on every subsequent call once the connection is closed).
type connClosedMsg struct{}

// Client wraps the socket connection to the daemon.
type Client struct {
	conn net.Conn
	enc  *json.Encoder
}

func NewClient(conn net.Conn) *Client {
	return &Client{conn: conn, enc: json.NewEncoder(conn)}
}

func (c *Client) Send(cmd daemon.Cmd) error {
	return c.enc.Encode(cmd)
}

func (c *Client) Close() { _ = c.conn.Close() }

// WaitForEvent returns a tea.Cmd that blocks until the next daemon event
// arrives. A malformed line is skipped (kept scanning) rather than treated as
// a dead connection; only sc.Scan() returning false — true EOF/read error —
// is terminal and reported via connClosedMsg.
func WaitForEvent(sc *bufio.Scanner) tea.Cmd {
	return func() tea.Msg {
		for sc.Scan() {
			var evt daemon.Evt
			if err := json.Unmarshal(sc.Bytes(), &evt); err == nil {
				return evtMsg(evt)
			}
		}
		return connClosedMsg{}
	}
}

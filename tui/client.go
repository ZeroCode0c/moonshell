package tui

import (
	"bufio"
	"encoding/json"
	"net"

	"shellscheduler/daemon"
	tea "github.com/charmbracelet/bubbletea"
)

// evtMsg wraps a daemon event as a Bubbletea message.
type evtMsg daemon.Evt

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

// WaitForEvent returns a tea.Cmd that blocks until the next daemon event arrives.
func WaitForEvent(sc *bufio.Scanner) tea.Cmd {
	return func() tea.Msg {
		if sc.Scan() {
			var evt daemon.Evt
			if err := json.Unmarshal(sc.Bytes(), &evt); err == nil {
				return evtMsg(evt)
			}
		}
		return evtMsg{Type: daemon.EvtError, Msg: "connection closed"}
	}
}

package store

import (
	"fmt"
	"strings"
	"time"
)

type Status int

const (
	StatusDraft Status = iota
	StatusBlocked
	StatusQueued
	StatusRunning
	StatusPaused
	StatusDone
	StatusFailed
	StatusSkipped
	StatusCancelled
	StatusInterrupted
)

var statusNames = [...]string{
	"DRAFT", "BLOCKED", "QUEUED", "RUNNING", "PAUSED",
	"DONE", "FAILED", "SKIPPED", "CANCELLED", "INTERRUPTED",
}

func (s Status) String() string {
	if int(s) < len(statusNames) {
		return statusNames[s]
	}
	return "?"
}

func (s Status) IsTerminal() bool {
	return s == StatusDone || s == StatusFailed || s == StatusSkipped ||
		s == StatusCancelled || s == StatusInterrupted
}

func (s Status) IsActive() bool {
	return s == StatusRunning || s == StatusPaused
}

type FailPolicy string

const (
	FailPolicyBlock FailPolicy = "block_dependents"
	FailPolicySkip  FailPolicy = "skip_dependents"
)

type ProgressCfg struct {
	Strategy string `json:"strategy"`          // proc_io_read|proc_io_write|file_growth|stdout_regex|stderr_regex|none
	Pattern  string `json:"pattern,omitempty"` // regex (for *_regex strategies)
	Group    int    `json:"group,omitempty"`
	Path     string `json:"path,omitempty"`    // target path (file_growth)
	TotalSrc bool   `json:"total_src,omitempty"`
	Total    int64  `json:"total,omitempty"`
}

type RetryConfig struct {
	Max   int           `json:"max"`
	Delay time.Duration `json:"delay"`
}

// Host represents a remote machine running a shellscheduler daemon.
type Host struct {
	ID          string `json:"id"`
	Alias       string `json:"alias"`
	SSHAddr     string `json:"ssh_addr"`              // "user@host" or "user@host:22"
	DaemonPort  int    `json:"daemon_port"`            // TCP port, default 8787
	Token       string `json:"token"`                  // shared secret (auto-generated)
	InstallPath string `json:"install_path,omitempty"` // default ~/.local/bin/shellscheduler
}

func (h *Host) EffectivePort() int {
	if h.DaemonPort > 0 {
		return h.DaemonPort
	}
	return 8787
}

// TCPAddr returns host:port for the daemon's TCP listener.
// The SSH port (if present in SSHAddr) is stripped; only the hostname is used.
func (h *Host) TCPAddr() string {
	hostPart := h.SSHAddr
	if at := strings.LastIndex(hostPart, "@"); at >= 0 {
		hostPart = hostPart[at+1:]
	}
	// strip ssh port suffix if user wrote "user@host:22"
	if colon := strings.LastIndex(hostPart, ":"); colon >= 0 {
		hostPart = hostPart[:colon]
	}
	return fmt.Sprintf("%s:%d", hostPart, h.EffectivePort())
}

type Task struct {
	// Definition (set at creation, immutable after)
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Command     string            `json:"command"`
	Shell       string            `json:"shell,omitempty"`
	WorkDir     string            `json:"workdir,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	DependsOn   []string          `json:"depends_on,omitempty"`
	Timeout     time.Duration     `json:"timeout,omitempty"`
	Retry       RetryConfig       `json:"retry,omitempty"`
	ProgressCfg *ProgressCfg      `json:"progress_cfg,omitempty"`
	OnFail      FailPolicy        `json:"on_fail,omitempty"`
	HostID      string            `json:"host_id,omitempty"` // empty = local

	// Runtime state (mutable, persisted)
	Status     Status        `json:"status"`
	Progress   float64       `json:"progress"`    // 0–1; −1 = indeterminate
	BytesDone  int64         `json:"bytes_done"`
	BytesTotal int64         `json:"bytes_total"` // −1 = unknown
	Speed      int64         `json:"speed"`       // bytes/sec
	ETA        time.Duration `json:"eta"`         // −1 = unknown
	StartedAt  time.Time     `json:"started_at,omitempty"`
	FinishedAt time.Time     `json:"finished_at,omitempty"`
	ErrMsg     string        `json:"err_msg,omitempty"`
	LogPath    string        `json:"log_path,omitempty"`
}

func (t *Task) DisplayName() string {
	if t.Name != "" {
		return t.Name
	}
	if len(t.Command) > 60 {
		return t.Command[:59] + "…"
	}
	return t.Command
}

type Template struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Command string            `json:"command"`
	WorkDir string            `json:"workdir,omitempty"`
	Shell   string            `json:"shell,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

type State struct {
	Tasks     []*Task     `json:"tasks"`
	PoolSize  int         `json:"pool_size"`
	Templates []*Template `json:"templates,omitempty"`
	Hosts     []*Host     `json:"hosts,omitempty"`
}

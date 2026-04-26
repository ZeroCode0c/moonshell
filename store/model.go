package store

import "time"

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
}

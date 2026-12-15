package daemon

import "github.com/ZeroCode0c/moonshell/store"

// Cmd is sent from TUI → daemon.
type Cmd struct {
	Type     string          `json:"type"`
	Task     *store.Task     `json:"task,omitempty"`     // AddTask
	Template *store.Template `json:"template,omitempty"` // AddTemplate / UpdateTemplate
	Host     *store.Host     `json:"host,omitempty"`     // AddHost
	ID       string          `json:"id,omitempty"`       // task/template/host commands
	HostID   string          `json:"host_id,omitempty"`  // route AddTask to remote host
	Size     int             `json:"size,omitempty"`     // SetPool
	Deps     []string        `json:"deps,omitempty"`     // SetDeps
	WorkDir  string          `json:"work_dir,omitempty"` // SetWorkDir
	Command  string          `json:"command,omitempty"`  // SetCommand
	Token    string          `json:"token,omitempty"`    // Auth (TCP connections)
	Password string          `json:"password,omitempty"` // SudoAuth
}

// Evt is sent from daemon → TUI.
type Evt struct {
	Type       string            `json:"type"`
	Tasks      []*store.Task     `json:"tasks,omitempty"`       // StateSnapshot
	Templates  []*store.Template `json:"templates,omitempty"`   // StateSnapshot
	Hosts      []*store.Host     `json:"hosts,omitempty"`       // StateSnapshot
	HostStatus map[string]string `json:"host_status,omitempty"` // hostID → status string
	HostMsg    map[string]string `json:"host_msg,omitempty"`    // hostID → last status message (StateSnapshot)
	PoolSize   int               `json:"pool_size,omitempty"`
	Task       *store.Task       `json:"task,omitempty"`        // TaskUpdate
	TaskID     string            `json:"task_id,omitempty"`     // LogLine
	Line       string            `json:"line,omitempty"`        // LogLine — stdout/stderr merged (pty), may carry ANSI
	Msg        string            `json:"msg,omitempty"`         // Error / HostStatus msg
	HostID     string            `json:"host_id,omitempty"`     // HostStatus target
	SudoStatus string            `json:"sudo_status,omitempty"` // SudoStatus event
	Password   string            `json:"password,omitempty"`    // AskpassPassword response
}

const (
	CmdAuth           = "Auth"
	CmdSubscribe      = "Subscribe"
	CmdGetState       = "GetState"
	CmdAddTask        = "AddTask"
	CmdCommitTask     = "CommitTask"
	CmdCommitAll      = "CommitAll"
	CmdPauseTask      = "PauseTask"
	CmdResumeTask     = "ResumeTask"
	CmdCancelTask     = "CancelTask"
	CmdResetTask      = "ResetTask"
	CmdRemoveTask     = "RemoveTask"
	CmdMoveUp         = "MoveUp"
	CmdMoveDown       = "MoveDown"
	CmdSetPool        = "SetPool"
	CmdSetDeps        = "SetDeps"
	CmdSetWorkDir     = "SetWorkDir"
	CmdSetCommand     = "SetCommand"
	CmdAddTemplate    = "AddTemplate"
	CmdUpdateTemplate = "UpdateTemplate"
	CmdRemoveTemplate = "RemoveTemplate"
	CmdAddHost        = "AddHost"
	CmdRemoveHost     = "RemoveHost"
	CmdInstallHost    = "InstallHost"
	CmdSetHost        = "SetHost"
	CmdSudoAuth       = "SudoAuth"
	CmdAskpassGet     = "AskpassGet"
	CmdShutdown       = "Shutdown"

	EvtStateSnapshot   = "StateSnapshot"
	EvtTaskUpdate      = "TaskUpdate"
	EvtLogLine         = "LogLine"
	EvtHostStatus      = "HostStatus"
	EvtError           = "Error"
	EvtAuthOK          = "AuthOK"
	EvtSudoStatus      = "SudoStatus"
	EvtAskpassPassword = "AskpassPassword"

	// Sudo status values carried in Evt.SudoStatus.
	SudoOK          = "ok"
	SudoRequired    = "required"
	SudoUnavailable = "unavailable"
	SudoFailed      = "failed"

	HostConnected  = "connected"
	HostConnecting = "connecting"
	HostOffline    = "offline"
	HostInstalling = "installing"

	// Error messages used in daemon responses and broadcast events.
	ErrAuthFailed    = "authentication failed"
	ErrRemoteOffline = "remote host is offline"
)

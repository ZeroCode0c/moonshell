package daemon

import "shellscheduler/store"

// Cmd is sent from TUI → daemon.
type Cmd struct {
	Type     string           `json:"type"`
	Task     *store.Task      `json:"task,omitempty"`     // AddTask
	Template *store.Template  `json:"template,omitempty"` // AddTemplate / UpdateTemplate
	Host     *store.Host      `json:"host,omitempty"`     // AddHost
	ID       string           `json:"id,omitempty"`       // task/template/host commands
	HostID   string           `json:"host_id,omitempty"`  // route AddTask to remote host
	Size     int              `json:"size,omitempty"`     // SetPool
	Deps     []string         `json:"deps,omitempty"`     // SetDeps
	WorkDir  string           `json:"work_dir,omitempty"` // SetWorkDir
	Command  string           `json:"command,omitempty"`  // SetCommand
	Token    string           `json:"token,omitempty"`    // Auth (TCP connections)
}

// Evt is sent from daemon → TUI.
type Evt struct {
	Type       string            `json:"type"`
	Tasks      []*store.Task     `json:"tasks,omitempty"`      // StateSnapshot
	Templates  []*store.Template `json:"templates,omitempty"`  // StateSnapshot
	Hosts      []*store.Host     `json:"hosts,omitempty"`      // StateSnapshot
	HostStatus map[string]string `json:"host_status,omitempty"`// hostID → status string
	PoolSize   int               `json:"pool_size,omitempty"`
	Task       *store.Task       `json:"task,omitempty"`       // TaskUpdate
	TaskID     string            `json:"task_id,omitempty"`    // LogLine
	Stream     string            `json:"stream,omitempty"`     // LogLine
	Line       string            `json:"line,omitempty"`       // LogLine
	Msg        string            `json:"msg,omitempty"`        // Error / HostStatus msg
	HostID     string            `json:"host_id,omitempty"`    // HostStatus target
}

const (
	CmdAuth          = "Auth"
	CmdSubscribe     = "Subscribe"
	CmdGetState      = "GetState"
	CmdAddTask       = "AddTask"
	CmdCommitTask    = "CommitTask"
	CmdCommitAll     = "CommitAll"
	CmdPauseTask     = "PauseTask"
	CmdResumeTask    = "ResumeTask"
	CmdCancelTask    = "CancelTask"
	CmdResetTask     = "ResetTask"
	CmdRemoveTask    = "RemoveTask"
	CmdMoveUp        = "MoveUp"
	CmdMoveDown      = "MoveDown"
	CmdSetPool       = "SetPool"
	CmdSetDeps       = "SetDeps"
	CmdSetWorkDir    = "SetWorkDir"
	CmdSetCommand    = "SetCommand"
	CmdAddTemplate    = "AddTemplate"
	CmdUpdateTemplate = "UpdateTemplate"
	CmdRemoveTemplate = "RemoveTemplate"
	CmdAddHost       = "AddHost"
	CmdRemoveHost    = "RemoveHost"
	CmdInstallHost   = "InstallHost"
	CmdSetHost       = "SetHost"
	CmdShutdown      = "Shutdown"

	EvtStateSnapshot = "StateSnapshot"
	EvtTaskUpdate    = "TaskUpdate"
	EvtLogLine       = "LogLine"
	EvtHostStatus    = "HostStatus"
	EvtError         = "Error"
	EvtAuthOK        = "AuthOK"

	HostConnected   = "connected"
	HostConnecting  = "connecting"
	HostOffline     = "offline"
	HostInstalling  = "installing"
)

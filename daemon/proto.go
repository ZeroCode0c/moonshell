package daemon

import "shellscheduler/store"

// Cmd is sent from TUI → daemon.
type Cmd struct {
	Type     string           `json:"type"`
	Task     *store.Task      `json:"task,omitempty"`     // AddTask
	Template *store.Template  `json:"template,omitempty"` // AddTemplate
	ID       string           `json:"id,omitempty"`       // task/template commands
	Size     int              `json:"size,omitempty"`     // SetPool
	Deps     []string         `json:"deps,omitempty"`     // SetDeps
	WorkDir  string           `json:"work_dir,omitempty"` // SetWorkDir
	Command  string           `json:"command,omitempty"`  // SetCommand
}

// Evt is sent from daemon → TUI.
type Evt struct {
	Type      string           `json:"type"`
	Tasks     []*store.Task    `json:"tasks,omitempty"`     // StateSnapshot
	Templates []*store.Template `json:"templates,omitempty"` // StateSnapshot
	PoolSize  int              `json:"pool_size,omitempty"`
	Task      *store.Task      `json:"task,omitempty"`      // TaskUpdate
	TaskID    string           `json:"task_id,omitempty"`   // LogLine
	Stream    string           `json:"stream,omitempty"`    // LogLine
	Line      string           `json:"line,omitempty"`      // LogLine
	Msg       string           `json:"msg,omitempty"`       // Error
}

const (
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
	CmdShutdown      = "Shutdown"

	EvtStateSnapshot = "StateSnapshot"
	EvtTaskUpdate    = "TaskUpdate"
	EvtLogLine       = "LogLine"
	EvtError         = "Error"
)

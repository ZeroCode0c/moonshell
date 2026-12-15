package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

type Store struct {
	path string

	// mu serializes Save: the scheduler runs one goroutine per active task
	// and each can trigger a save on completion, so concurrent Save calls
	// are expected, not exceptional. Without serialization, two writers to
	// the same fixed tmp path can interleave (A writes tmp, B overwrites
	// tmp, A renames B's data, B's rename then fails with ENOENT) and
	// silently drop a state.json update — callers do `_ = st.Save(...)`.
	mu sync.Mutex
}

func New(dir string) (*Store, error) {
	// Owner only: state, task logs and the daemon socket live here.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{path: filepath.Join(dir, "state.json")}, nil
}

func (s *Store) Load() (*State, error) {
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return &State{PoolSize: 2}, nil
	}
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, err
	}
	// Tasks that were running when daemon died become Interrupted.
	for _, t := range st.Tasks {
		if t.Status.IsActive() {
			t.Status = StatusInterrupted
		}
	}
	return &st, nil
}

func (s *Store) Save(st *State) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func DataDir() string {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.Getenv("HOME") + "/.cache"
	}
	return filepath.Join(base, "moonshell")
}

func LogDir() string {
	return filepath.Join(DataDir(), "logs")
}

func SocketPath() string {
	return filepath.Join(DataDir(), "daemon.sock")
}

// AskpassScriptPath is the SUDO_ASKPASS helper the daemon (re)writes on
// startup and every task's environment points at (see exec.Run) — sudo's own
// ticket caching can't see the credential the daemon obtained (no tty, and
// every task is a fresh process), so tasks fetch the cached password from
// the daemon on demand via this script instead.
func AskpassScriptPath() string {
	return filepath.Join(DataDir(), "askpass.sh")
}

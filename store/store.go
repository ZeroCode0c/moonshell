package store

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type Store struct {
	path string
}

func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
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
	return filepath.Join(base, "shellscheduler")
}

func LogDir() string {
	return filepath.Join(DataDir(), "logs")
}

func SocketPath() string {
	return filepath.Join(DataDir(), "daemon.sock")
}

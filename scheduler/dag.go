package scheduler

import "github.com/ZeroCode0c/moonshell/store"

// commitStatus returns the status a DRAFT task should transition to when
// committed: QUEUED if all its dependencies are already DONE, BLOCKED
// otherwise. Shared by CommitTask and CommitAll so the branch can't drift.
func commitStatus(t *store.Task, byID map[string]*store.Task) store.Status {
	if dagReady(t, byID) {
		return store.StatusQueued
	}
	return store.StatusBlocked
}

// dagReady returns true if all dependencies of t are Done.
func dagReady(t *store.Task, byID map[string]*store.Task) bool {
	for _, dep := range t.DependsOn {
		d, ok := byID[dep]
		if !ok || d.Status != store.StatusDone {
			return false
		}
	}
	return true
}

// dagPropagate updates tasks that depend on a just-completed/failed task.
// Returns IDs of tasks that became newly QUEUED.
func dagPropagate(changed *store.Task, byID map[string]*store.Task) []string {
	var unblocked []string
	for _, t := range byID {
		if t.Status != store.StatusBlocked {
			continue
		}
		if !dependsOn(t, changed.ID) {
			continue
		}
		switch changed.Status {
		case store.StatusDone:
			if dagReady(t, byID) {
				t.Status = store.StatusQueued
				unblocked = append(unblocked, t.ID)
			}
		case store.StatusFailed, store.StatusCancelled, store.StatusSkipped:
			policy := changed.OnFail
			if policy == "" {
				policy = store.FailPolicyBlock
			}
			if policy == store.FailPolicySkip {
				t.Status = store.StatusSkipped
			}
			// else: stays BLOCKED permanently (shown as blocked with failed dep)
		}
	}
	return unblocked
}

func dependsOn(t *store.Task, id string) bool {
	for _, dep := range t.DependsOn {
		if dep == id {
			return true
		}
	}
	return false
}

// wouldCreateCycle reports whether making id depend on deps would create a
// cycle (directly or transitively) given the existing DependsOn edges in
// byID. It does not mutate anything — callers apply deps only if this
// returns false. This is the backend enforcement of the same invariant the
// TUI's interactive dep editor already checks client-side (wouldCreateCycle
// in tui/model.go) — without it, SetDeps had no protection against a cycle
// created through any other path, silently leaving tasks BLOCKED forever.
func wouldCreateCycle(id string, deps []string, byID map[string]*store.Task) bool {
	visited := make(map[string]bool)
	var reaches func(cur string) bool
	reaches = func(cur string) bool {
		if cur == id {
			return true
		}
		if visited[cur] {
			return false
		}
		visited[cur] = true
		t, ok := byID[cur]
		if !ok {
			return false
		}
		for _, dep := range t.DependsOn {
			if reaches(dep) {
				return true
			}
		}
		return false
	}
	for _, dep := range deps {
		if dep == id || reaches(dep) {
			return true
		}
	}
	return false
}

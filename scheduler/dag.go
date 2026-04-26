package scheduler

import "shellscheduler/store"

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

package scheduler

import (
	"testing"

	"github.com/ZeroCode0c/moonshell/store"
)

func task(id string, status store.Status, deps ...string) *store.Task {
	return &store.Task{ID: id, Status: status, DependsOn: deps}
}

func byID(tasks ...*store.Task) map[string]*store.Task {
	m := make(map[string]*store.Task, len(tasks))
	for _, t := range tasks {
		m[t.ID] = t
	}
	return m
}

func TestDagReady(t *testing.T) {
	cases := []struct {
		name string
		task *store.Task
		byID map[string]*store.Task
		want bool
	}{
		{
			name: "no deps is always ready",
			task: task("a", store.StatusBlocked),
			byID: byID(task("a", store.StatusBlocked)),
			want: true,
		},
		{
			name: "single dep done",
			task: task("a", store.StatusBlocked, "b"),
			byID: byID(task("a", store.StatusBlocked, "b"), task("b", store.StatusDone)),
			want: true,
		},
		{
			name: "single dep not done",
			task: task("a", store.StatusBlocked, "b"),
			byID: byID(task("a", store.StatusBlocked, "b"), task("b", store.StatusRunning)),
			want: false,
		},
		{
			name: "one of many deps not done",
			task: task("a", store.StatusBlocked, "b", "c"),
			byID: byID(
				task("a", store.StatusBlocked, "b", "c"),
				task("b", store.StatusDone),
				task("c", store.StatusQueued),
			),
			want: false,
		},
		{
			name: "all of many deps done",
			task: task("a", store.StatusBlocked, "b", "c"),
			byID: byID(
				task("a", store.StatusBlocked, "b", "c"),
				task("b", store.StatusDone),
				task("c", store.StatusDone),
			),
			want: true,
		},
		{
			name: "missing dep is never ready",
			task: task("a", store.StatusBlocked, "ghost"),
			byID: byID(task("a", store.StatusBlocked, "ghost")),
			want: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := dagReady(c.task, c.byID); got != c.want {
				t.Errorf("dagReady() = %v, want %v", got, c.want)
			}
		})
	}
}

func TestDagPropagate_UnblocksOnlyWhenAllDepsDone(t *testing.T) {
	// Diamond: d depends on b and c, both of which depend on a.
	a := task("a", store.StatusDone)
	b := task("b", store.StatusBlocked, "a")
	c := task("c", store.StatusRunning, "a")
	d := task("d", store.StatusBlocked, "b", "c")
	all := byID(a, b, c, d)

	unblocked := dagPropagate(a, all)
	// b is ready (its only dep, a, is Done) — unblocked to Queued.
	// d is NOT ready yet — dagPropagate only looks at direct dependents of a,
	// and d doesn't depend on a directly.
	assertUnblocked(t, unblocked, "b")
	if d.Status != store.StatusBlocked {
		t.Errorf("d.Status = %v, want still Blocked (c not done yet)", d.Status)
	}

	// b actually finishes running — d still isn't ready, c hasn't.
	b.Status = store.StatusDone
	unblocked = dagPropagate(b, all)
	if len(unblocked) != 0 {
		t.Errorf("unblocked = %v, want empty (c not done yet)", unblocked)
	}
	if d.Status != store.StatusBlocked {
		t.Errorf("d.Status = %v, want still Blocked (c not done yet)", d.Status)
	}

	// Now c finishes too — d should finally become ready.
	c.Status = store.StatusDone
	unblocked = dagPropagate(c, all)
	assertUnblocked(t, unblocked, "d")
	if d.Status != store.StatusQueued {
		t.Errorf("d.Status = %v, want Queued", d.Status)
	}
}

func TestDagPropagate_OnFailBlock(t *testing.T) {
	a := task("a", store.StatusFailed)
	a.OnFail = store.FailPolicyBlock
	b := task("b", store.StatusBlocked, "a")
	all := byID(a, b)

	dagPropagate(a, all)
	if b.Status != store.StatusBlocked {
		t.Errorf("b.Status = %v, want Blocked (block_dependents policy)", b.Status)
	}
}

func TestDagPropagate_OnFailBlockIsDefault(t *testing.T) {
	a := task("a", store.StatusFailed) // OnFail left as zero value ("")
	b := task("b", store.StatusBlocked, "a")
	all := byID(a, b)

	dagPropagate(a, all)
	if b.Status != store.StatusBlocked {
		t.Errorf("b.Status = %v, want Blocked (empty OnFail must default to block)", b.Status)
	}
}

func TestDagPropagate_OnFailSkip(t *testing.T) {
	a := task("a", store.StatusFailed)
	a.OnFail = store.FailPolicySkip
	b := task("b", store.StatusBlocked, "a")
	all := byID(a, b)

	unblocked := dagPropagate(a, all)
	if len(unblocked) != 0 {
		t.Errorf("unblocked = %v, want empty (Skipped tasks aren't reported as unblocked)", unblocked)
	}
	if b.Status != store.StatusSkipped {
		t.Errorf("b.Status = %v, want Skipped", b.Status)
	}
}

func TestDagPropagate_IgnoresUnrelatedTasks(t *testing.T) {
	a := task("a", store.StatusDone)
	unrelated := task("z", store.StatusBlocked, "other")
	all := byID(a, unrelated)

	dagPropagate(a, all)
	if unrelated.Status != store.StatusBlocked {
		t.Errorf("unrelated task should be untouched, got %v", unrelated.Status)
	}
}

func assertUnblocked(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("unblocked = %v, want %v", got, want)
	}
	wantSet := make(map[string]bool, len(want))
	for _, id := range want {
		wantSet[id] = true
	}
	for _, id := range got {
		if !wantSet[id] {
			t.Errorf("unexpected id %q in unblocked = %v", id, got)
		}
	}
}

func TestWouldCreateCycle(t *testing.T) {
	// b depends on a; c depends on b.
	a := task("a", store.StatusDone)
	b := task("b", store.StatusBlocked, "a")
	c := task("c", store.StatusBlocked, "b")
	all := byID(a, b, c)

	t.Run("self-reference", func(t *testing.T) {
		if !wouldCreateCycle("a", []string{"a"}, all) {
			t.Error("expected self-reference to be flagged as a cycle")
		}
	})

	t.Run("direct cycle", func(t *testing.T) {
		// a depending on b would close a -> b -> a (b already depends on a).
		if !wouldCreateCycle("a", []string{"b"}, all) {
			t.Error("expected direct cycle to be detected")
		}
	})

	t.Run("transitive cycle", func(t *testing.T) {
		// a depending on c would close a -> c -> b -> a.
		if !wouldCreateCycle("a", []string{"c"}, all) {
			t.Error("expected transitive cycle to be detected")
		}
	})

	t.Run("no cycle", func(t *testing.T) {
		// c depending on a is fine — a has no deps.
		if wouldCreateCycle("c", []string{"a"}, all) {
			t.Error("did not expect a cycle")
		}
	})

	t.Run("unrelated new leaf", func(t *testing.T) {
		d := task("d", store.StatusDraft)
		all2 := byID(a, b, c, d)
		if wouldCreateCycle("d", []string{"a", "b"}, all2) {
			t.Error("did not expect a cycle for a fresh task depending on existing ones")
		}
	})
}

func TestCommitStatus(t *testing.T) {
	depDone := task("dep", store.StatusDone)
	depPending := task("dep", store.StatusRunning)

	t.Run("ready deps -> Queued", func(t *testing.T) {
		tt := task("a", store.StatusDraft, "dep")
		if got := commitStatus(tt, byID(tt, depDone)); got != store.StatusQueued {
			t.Errorf("commitStatus() = %v, want Queued", got)
		}
	})

	t.Run("pending deps -> Blocked", func(t *testing.T) {
		tt := task("a", store.StatusDraft, "dep")
		if got := commitStatus(tt, byID(tt, depPending)); got != store.StatusBlocked {
			t.Errorf("commitStatus() = %v, want Blocked", got)
		}
	})
}

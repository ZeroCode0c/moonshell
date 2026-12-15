package tui

import (
	"testing"

	"github.com/ZeroCode0c/moonshell/store"
)

// TestOpenMenuModal_SubmenuSelectionsStayOpen guards against a regression
// where every "?" menu entry that navigates to a follow-up modeChoice screen
// (edit, delete, manage templates, remote hosts…) got that screen silently
// discarded: the wrapper in openMenuModal reset m.mode back to modeNormal
// right after Exec ran, because it only checked "is mode still modeChoice"
// -- which is always true for these, since the submenu they navigate to is
// itself a modeChoice screen. Direct key access (pressing "M" outside the
// menu) was unaffected, which is why this went unnoticed: only the "?" menu
// path was broken.
func TestOpenMenuModal_SubmenuSelectionsStayOpen(t *testing.T) {
	m := New(nil, nil)
	m.tasks = []*store.Task{{ID: "1", Command: "echo hi", Status: store.StatusDraft}}
	m.templates = []*store.Template{{ID: "a", Name: "build", Command: "make"}}

	tm, _ := m.openMenuModal()
	m = tm.(Model)
	if m.mode != modeChoice {
		t.Fatalf("mode after openMenuModal = %v, want modeChoice", m.mode)
	}
	menuTitle := m.choiceTitle

	manageTpl, ok := hasChoiceKey(m.choiceItems, "M")
	if !ok {
		t.Fatal(`"M" missing from the "?" menu`)
	}
	manageTpl.onSelect(&m)
	if m.mode != modeChoice {
		t.Fatalf(`after selecting "M" from the menu: mode = %v, want modeChoice (submenu got closed)`, m.mode)
	}
	if m.choiceTitle == menuTitle {
		t.Fatalf(`after selecting "M": choiceTitle unchanged (%q) -- still showing the "?" menu, not the template manager`, m.choiceTitle)
	}

	if _, ok := hasChoiceKey(m.choiceItems, "1"); !ok {
		t.Fatal(`row "1" missing from the template manager after selecting "M" from the menu`)
	}
}

// TestOpenMenuModal_PlainActionsStillClose guards the other half of the same
// fix: actions that don't navigate anywhere (e.g. duplicate) must still
// auto-close the menu back to modeNormal.
func TestOpenMenuModal_PlainActionsStillClose(t *testing.T) {
	m := New(nil, nil)
	m.tasks = []*store.Task{{ID: "1", Command: "echo hi", Status: store.StatusDraft}}

	tm, _ := m.openMenuModal()
	m = tm.(Model)

	toggle, ok := hasChoiceKey(m.choiceItems, "l")
	if !ok {
		t.Fatal(`"l" (toggle log pane) missing from the menu`)
	}
	toggle.onSelect(&m)
	if m.mode != modeNormal {
		t.Fatalf("after a plain action (toggle log pane): mode = %v, want modeNormal (menu should auto-close)", m.mode)
	}
}

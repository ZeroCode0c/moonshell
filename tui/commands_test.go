package tui

import (
	"testing"

	"github.com/ZeroCode0c/moonshell/store"
)

func hasKey(cmds []UICmd, key string) (UICmd, bool) {
	for _, c := range cmds {
		if c.Key == key {
			return c, true
		}
	}
	return UICmd{}, false
}

// TestNormalCmds_TemplateManagementAlwaysDiscoverable guards the fix for
// template rename/delete being unreachable: "t" (use template) used to be
// hidden from the "?" menu entirely until a template already existed —
// unlike "H" (hosts), which is always shown — so there was no way to even
// find template management with zero templates saved. "M" (manage
// templates) is a new direct, one-hop entry point to rename/edit/delete,
// instead of requiring "t" -> "M" -> pick one.
func TestNormalCmds_TemplateManagementAlwaysDiscoverable(t *testing.T) {
	m := New(nil, nil)

	// With zero templates, both entries must still be present.
	m.templates = nil
	cmds := m.normalCmds()
	if _, ok := hasKey(cmds, "t"); !ok {
		t.Error(`"t" (use template) missing from the menu with zero templates saved`)
	}
	if _, ok := hasKey(cmds, "M"); !ok {
		t.Error(`"M" (manage templates) missing from the menu with zero templates saved`)
	}

	// With templates saved, both must still be present and reflect the count.
	m.templates = []*store.Template{{ID: "a", Name: "one"}, {ID: "b", Name: "two"}}
	cmds = m.normalCmds()
	useTpl, ok := hasKey(cmds, "t")
	if !ok {
		t.Fatal(`"t" missing from the menu with templates saved`)
	}
	if useTpl.Label != "use template…  (2 saved)" {
		t.Errorf("use template label = %q, want it to mention 2 saved", useTpl.Label)
	}
	manageTpl, ok := hasKey(cmds, "M")
	if !ok {
		t.Fatal(`"M" missing from the menu with templates saved`)
	}
	if manageTpl.Label != "manage templates…  (2 saved)" {
		t.Errorf("manage templates label = %q, want it to mention 2 saved", manageTpl.Label)
	}
}

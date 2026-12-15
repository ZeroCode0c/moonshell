package tui

import (
	"testing"

	"github.com/ZeroCode0c/moonshell/store"
)

// TestSetupTemplateManager_EmptyStateMessage guards against the manager
// modal looking broken (just a bare separator + "close") when no templates
// have been saved yet — it should say so explicitly.
func TestSetupTemplateManager_EmptyStateMessage(t *testing.T) {
	m := New(nil, nil)
	m.templates = nil

	m.setupTemplateManager()

	if m.mode != modeChoice {
		t.Fatalf("mode = %v, want modeChoice", m.mode)
	}
	if len(m.choiceInfo) == 0 {
		t.Error("choiceInfo is empty, want a message explaining there are no templates yet")
	}
	if _, ok := hasChoiceKey(m.choiceItems, "q"); !ok {
		t.Error(`"q" (close) missing from an empty template manager`)
	}
}

func TestSetupTemplateManager_ListsExistingTemplates(t *testing.T) {
	m := New(nil, nil)
	m.templates = nil
	m.setupTemplateManager()
	if len(m.choiceInfo) == 0 {
		t.Fatal("expected empty-state message when there are no templates")
	}

	m2 := New(nil, nil)
	m2.templates = []*store.Template{{ID: "a", Name: "build", Command: "make"}}
	m2.setupTemplateManager()
	if len(m2.choiceInfo) != 0 {
		t.Errorf("choiceInfo = %v, want no empty-state message once a template exists", m2.choiceInfo)
	}
	if _, ok := hasChoiceKey(m2.choiceItems, "1"); !ok {
		t.Error("expected a selectable row for the one saved template")
	}
}

func hasChoiceKey(items []choiceItem, key string) (choiceItem, bool) {
	for _, it := range items {
		if it.Key == key {
			return it, true
		}
	}
	return choiceItem{}, false
}

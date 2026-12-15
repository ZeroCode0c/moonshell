package tui

import (
	"os"
	"testing"

	execpkg "github.com/ZeroCode0c/moonshell/exec"
)

func TestShellQuote(t *testing.T) {
	cases := map[string]string{
		"ll":       "'ll'",
		"it's":     `'it'\''s'`,
		"":         "''",
		"no-quote": "'no-quote'",
	}
	for in, want := range cases {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckExecutable_RealBuiltinAndPathCommandsPassWithoutShellingOut(t *testing.T) {
	// These resolve via the fast exec.LookPath / builtin-map path and must
	// not need shellKnowsCommand at all — cheap sanity check that the common
	// case wasn't slowed down or broken by the alias-aware fallback.
	if msg := checkExecutable("echo hi", "/bin/sh"); msg != "" {
		t.Errorf("echo (builtin) = %q, want no warning", msg)
	}
	if msg := checkExecutable("ls -la", execpkg.ResolveShell("")); msg != "" {
		t.Errorf("ls (on PATH) = %q, want no warning", msg)
	}
}

func TestCheckExecutable_UnknownCommandStillWarns(t *testing.T) {
	shell := execpkg.ResolveShell("")
	msg := checkExecutable("definitely-not-a-real-command-xyz123", shell)
	if msg == "" {
		t.Error("expected a warning for a command that is neither on PATH nor a known alias")
	}
}

func TestCheckExecutable_ShellAliasNoLongerFalsePositives(t *testing.T) {
	shell := execpkg.ResolveShell("")
	if !shellKnowsCommand(shell, "ls") {
		t.Skip("environment's shell doesn't recognize a trivial `command -v ls` — skipping alias-specific check")
	}
	// MOONSHELL_TEST_ALIAS names an alias or function defined in your shell
	// config (not on PATH, not a builtin), only resolvable by actually asking
	// the shell. Before the shellKnowsCommand fallback, checkExecutable always
	// warned "not in PATH" for such names even though the task runs fine
	// (exec.Run uses -i -l too). Example: MOONSHELL_TEST_ALIAS=ll go test ./tui
	alias := os.Getenv("MOONSHELL_TEST_ALIAS")
	if alias == "" {
		t.Skip("set MOONSHELL_TEST_ALIAS to an alias from your shell config to run this check")
	}
	if !shellKnowsCommand(shell, alias) {
		t.Skipf("%s is not defined in this environment's shell config", alias)
	}
	if msg := checkExecutable(alias, shell); msg != "" {
		t.Errorf("checkExecutable(%s) = %q, want no warning (it's a real shell alias)", alias, msg)
	}
}

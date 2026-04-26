package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"shellscheduler/store"
)

// Warning categories — used in both validate.go and view.go.
const (
	warnCatSyntax  = "syntax"
	warnCatCmd     = "command"
	warnCatWorkDir = "workdir"
	warnCatPath    = "path"
)

type Warning struct {
	Cat  string // category
	Msg  string
}

func (w Warning) String() string { return w.Cat + ": " + w.Msg }

// validateTask returns warnings for a task. Empty slice = all good.
func validateTask(t *store.Task) []Warning {
	var warns []Warning

	shell := t.Shell
	if shell == "" {
		shell = os.Getenv("SHELL")
	}

	// 1. Shell syntax check (bash -n / zsh -n).
	if syn := checkSyntax(t.Command, shell); syn != "" {
		warns = append(warns, Warning{warnCatSyntax, syn})
	}

	// 2. Executable existence.
	if msg := checkExecutable(t.Command); msg != "" {
		warns = append(warns, Warning{warnCatCmd, msg})
	}

	// 3. WorkDir existence.
	if t.WorkDir != "" {
		if _, err := os.Stat(t.WorkDir); os.IsNotExist(err) {
			warns = append(warns, Warning{warnCatWorkDir, t.WorkDir})
		}
	}

	// 4. Undefined environment variables referenced in the command.
	for _, v := range checkEnvVars(t.Command, t.Env) {
		warns = append(warns, v)
	}

	// 5. Input-like path arguments that don't exist.
	base := t.WorkDir
	for _, p := range extractInputPaths(t.Command) {
		abs := p
		if !filepath.IsAbs(p) && base != "" {
			abs = filepath.Join(base, p)
		}
		if _, err := os.Stat(abs); os.IsNotExist(err) {
			warns = append(warns, Warning{warnCatPath, p})
		}
	}

	return warns
}

// ── Env var check ─────────────────────────────────────────────────────────────

var reEnvVar = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z_0-9]*)\}?`)

// knownSpecial holds shell/POSIX special vars that are always defined.
var knownSpecial = map[string]bool{
	"HOME": true, "USER": true, "PATH": true, "SHELL": true, "PWD": true,
	"OLDPWD": true, "TERM": true, "LANG": true, "LC_ALL": true,
	"0": true, "1": true, "2": true, "3": true, "4": true, "5": true,
	"6": true, "7": true, "8": true, "9": true,
	"#": true, "@": true, "*": true, "?": true, "$": true, "!": true,
	"IFS": true, "OPTIND": true, "OPTARG": true,
}

func checkEnvVars(cmdStr string, taskEnv map[string]string) []Warning {
	// Build lookup of defined vars: system environment + task-specific.
	defined := map[string]bool{}
	for _, kv := range os.Environ() {
		if i := strings.IndexByte(kv, '='); i > 0 {
			defined[kv[:i]] = true
		}
	}
	for k := range taskEnv {
		defined[k] = true
	}

	seen := map[string]bool{}
	var warns []Warning
	for _, m := range reEnvVar.FindAllStringSubmatch(cmdStr, -1) {
		name := m[1]
		if knownSpecial[name] || defined[name] || seen[name] {
			continue
		}
		seen[name] = true
		warns = append(warns, Warning{"env", "$" + name + " not set"})
	}
	return warns
}

// ── Output conflict check ─────────────────────────────────────────────────────

// CheckOutputConflicts returns warnings when two tasks in the slice write to the same path.
func CheckOutputConflicts(tasks []*store.Task) []Warning {
	paths := map[string]string{} // path → first task display name
	var warns []Warning
	for _, t := range tasks {
		for _, p := range extractOutputPaths(t.Command) {
			if first, ok := paths[p]; ok {
				warns = append(warns, Warning{warnCatPath,
					"output conflict on " + p + " (also written by: " + first + ")"})
			} else {
				paths[p] = t.DisplayName()
			}
		}
	}
	return warns
}

func extractOutputPaths(cmdStr string) []string {
	tokens := splitTokens(cmdStr)
	var paths []string
	outputFlags := map[string]bool{
		"-o": true, "--output": true, "--out": true, "--log-file": true,
	}
	for i, tok := range tokens {
		if i == 0 {
			continue
		}
		prev := tokens[i-1]
		// Token after a redirect operator or output flag.
		if prev == ">" || prev == ">>" || prev == "2>" || prev == "&>" || outputFlags[prev] {
			if isPathLike(tok) || !strings.HasPrefix(tok, "-") {
				paths = append(paths, expandTilde(tok))
			}
			continue
		}
		// Inline redirect like "2>/dev/null".
		for _, r := range []string{">", ">>"} {
			if idx := strings.Index(tok, r); idx >= 0 {
				p := tok[idx+len(r):]
				if isPathLike(p) {
					paths = append(paths, expandTilde(p))
				}
			}
		}
	}
	return paths
}

// ── Shell syntax ──────────────────────────────────────────────────────────────

func checkSyntax(cmdStr, shell string) string {
	if shell == "" {
		shell = "bash"
	}
	base := filepath.Base(shell)
	if base != "bash" && base != "sh" && base != "zsh" && base != "dash" {
		return "" // can't check unknown shells
	}
	out, err := exec.Command(shell, "-n", "-c", cmdStr).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		// Strip leading "shell: -c:" prefix that bash adds.
		if idx := strings.Index(msg, ": -c:"); idx >= 0 {
			msg = strings.TrimSpace(msg[idx+5:])
		}
		return msg
	}
	return ""
}

// ── Executable check ──────────────────────────────────────────────────────────

var shellBuiltins = map[string]bool{
	"cd": true, "echo": true, "export": true, "source": true, ".": true,
	"exit": true, "set": true, "unset": true, "alias": true, "eval": true,
	"exec": true, "read": true, "test": true, "[": true, "[[": true,
	"true": true, "false": true, "pwd": true, "printf": true, "local": true,
	"return": true, "shift": true, "trap": true, "wait": true, "jobs": true,
	"declare": true, "typeset": true, "time": true, "umask": true, "hash": true,
}

var transparentPrefixes = map[string]bool{
	"sudo": true, "env": true, "nice": true, "nohup": true,
	"xargs": true, "stdbuf": true, "ionice": true, "timeout": true,
}

func checkExecutable(cmdStr string) string {
	tokens := splitTokens(cmdStr)
	if len(tokens) == 0 {
		return ""
	}
	// Skip VAR=val assignments at the front.
	for len(tokens) > 0 && strings.ContainsRune(tokens[0], '=') {
		tokens = tokens[1:]
	}
	// Skip transparent wrappers (sudo, env, …).
	for len(tokens) > 1 && transparentPrefixes[tokens[0]] {
		tokens = tokens[1:]
	}
	if len(tokens) == 0 {
		return ""
	}
	exe := tokens[0]
	if shellBuiltins[exe] {
		return ""
	}
	if strings.ContainsRune(exe, '/') {
		if _, err := os.Stat(exe); os.IsNotExist(err) {
			return exe + " (not found)"
		}
		return ""
	}
	if _, err := exec.LookPath(exe); err != nil {
		return exe + " (not in PATH)"
	}
	return ""
}

// ── Path extraction ───────────────────────────────────────────────────────────

// extractInputPaths returns tokens from cmdStr that look like filesystem paths
// and are likely inputs (not outputs). We skip tokens after redirect operators.
func extractInputPaths(cmdStr string) []string {
	tokens := splitTokens(cmdStr)
	var paths []string
	skipNext := false
	redirects := map[string]bool{">": true, ">>": true, "2>": true, "&>": true, "1>": true}
	outputFlags := map[string]bool{
		"-o": true, "--output": true, "--log-file": true, "--out": true,
		"-f": true, // tar -f is the archive itself (could be output); skip to be safe
	}
	for i, tok := range tokens {
		if skipNext {
			skipNext = false
			continue
		}
		if redirects[tok] || outputFlags[tok] {
			skipNext = true
			continue
		}
		// Also skip the token immediately after a redirect embedded in the token,
		// e.g. "2>/dev/null" — just skip the whole thing.
		for r := range redirects {
			if strings.HasPrefix(tok, r) {
				goto nextToken
			}
		}
		_ = i
		if isPathLike(tok) {
			paths = append(paths, expandTilde(tok))
		}
	nextToken:
	}
	return paths
}

func isPathLike(s string) bool {
	return strings.HasPrefix(s, "/") ||
		strings.HasPrefix(s, "~/") ||
		strings.HasPrefix(s, "./") ||
		strings.HasPrefix(s, "../")
}

func expandTilde(s string) string {
	if strings.HasPrefix(s, "~/") {
		home, _ := os.UserHomeDir()
		return home + s[1:]
	}
	return s
}

// splitTokens splits a shell command into tokens respecting single/double quotes.
func splitTokens(s string) []string {
	var tokens []string
	var cur strings.Builder
	inSingle, inDouble := false, false
	for _, ch := range s {
		switch {
		case ch == '\'' && !inDouble:
			inSingle = !inSingle
		case ch == '"' && !inSingle:
			inDouble = !inDouble
		case (ch == ' ' || ch == '\t' || ch == '\n') && !inSingle && !inDouble:
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(ch)
		}
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

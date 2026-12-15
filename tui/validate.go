package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	execpkg "github.com/ZeroCode0c/moonshell/exec"
	"github.com/ZeroCode0c/moonshell/i18n"
	"github.com/ZeroCode0c/moonshell/store"
)

// Warning categories — used in both validate.go and view.go.
const (
	warnCatSyntax  = "syntax"
	warnCatCmd     = "command"
	warnCatWorkDir = "workdir"
	warnCatPath    = "path"
	warnCatEnv     = "env"
)

type Warning struct {
	Cat string // category
	Msg string
}

// String renders the warning with its category translated, e.g. "path: ./in.txt".
func (w Warning) String() string { return i18n.T("warn.cat."+w.Cat) + ": " + w.Msg }

// validateTask returns warnings for a task. Empty slice = all good.
func validateTask(t *store.Task) []Warning {
	var warns []Warning

	// Same resolution exec.Run itself uses (task.Shell override → login shell
	// via getent → $SHELL → /bin/sh) so validation checks against the exact
	// shell that will actually run the task, not a separate guess.
	shell := execpkg.ResolveShell(t.Shell)

	// 1. Shell syntax check (bash -n / zsh -n).
	if syn := checkSyntax(t.Command, shell); syn != "" {
		warns = append(warns, Warning{warnCatSyntax, syn})
	}

	// 2. Executable existence.
	if msg := checkExecutable(t.Command, shell); msg != "" {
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
		warns = append(warns, Warning{warnCatEnv, i18n.T("warn.env_unset", "name", name)})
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
					i18n.T("warn.output_conflict", "path", p, "other", first)})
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

func checkExecutable(cmdStr, shell string) string {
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
			return i18n.T("warn.not_found", "exe", exe)
		}
		return ""
	}
	if _, err := exec.LookPath(exe); err == nil {
		return ""
	}
	// Not a plain executable on PATH — it may still be a shell alias or
	// function. Tasks now run via exec.ShellArgs' -i -l (see
	// exec.ResolveShell) specifically so aliases/functions from the user's
	// shell config resolve at execution time; without this fallback, a
	// perfectly runnable alias like `ll` would always show a false
	// "not in PATH" warning here.
	if shellKnowsCommand(shell, exe) {
		return ""
	}
	return i18n.T("warn.not_in_path", "exe", exe)
}

// shellKnowsCommand asks shell — via the exact same -i -l invocation
// exec.Run uses — whether exe resolves to anything: alias, function,
// builtin, or a real executable. Slower than a PATH scan (bash/zsh -i -l
// loads the full rc/profile chain), so it's only called once LookPath has
// already failed, not on every keystroke.
func shellKnowsCommand(shell, exe string) bool {
	args := execpkg.ShellArgs(shell, "command -v "+shellQuote(exe))
	return exec.Command(shell, args...).Run() == nil
}

// shellQuote wraps s in single quotes, escaping any embedded ones, so a
// single command token can be spliced safely into a shell -c string.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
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

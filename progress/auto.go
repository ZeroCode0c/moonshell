package progress

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"shellscheduler/store"
)

// ForCommand selects the best Strategy for a command string.
// cfg overrides auto-detection; pass nil to use heuristics.
//
// Auto-detection priority:
//
//  1. 7z / 7za   — ProcIORead with source-total (compress) or archive-size (extract)
//  2. rar / unrar — Composite: StdoutRegex("(\d+)%") + ProcIORead fallback
//  3. coreutils  — system `progress` binary (tar-create and dd get special totals)
//  4. generic    — ProcIORead{Total: largest accessible input argument}
func ForCommand(cmdStr, workDir string, cfg *store.ProgressCfg) Strategy {
	if cfg != nil {
		return fromCfg(cfg)
	}
	return autoDetect(cmdStr, workDir)
}

// fromCfg builds a Strategy from an explicit ProgressCfg.
func fromCfg(cfg *store.ProgressCfg) Strategy {
	switch cfg.Strategy {
	case "proc_io_read":
		return ProcIORead{Total: cfg.Total}
	case "proc_io_write":
		return ProcIOWrite{Total: cfg.Total}
	case "file_growth":
		return FileGrowth{Path: cfg.Path, Total: cfg.Total}
	case "stdout_regex":
		re, err := NewStdoutRegex(cfg.Pattern, cfg.Group)
		if err != nil {
			return None{}
		}
		return re
	case "none":
		return None{}
	}
	return None{}
}

func autoDetect(cmdStr, workDir string) Strategy {
	exe := cmdExe(cmdStr)

	// 7-Zip: track bytes read from source files (compress) or archive (extract).
	if exe == "7z" || exe == "7za" {
		return sevenZipStrategy(cmdStr, workDir)
	}

	// rar / unrar: parse percentage lines printed to stderr, fall back to rchar.
	if exe == "rar" || exe == "unrar" {
		return rarStrategy(cmdStr, workDir)
	}

	// Delegate to the system `progress` utility for coreutils commands.
	if IsAvailable() && coreutilsCmd[exe] {
		// tar create: `progress` compares write position to output file size and
		// reports 100% immediately because both grow at the same rate. Use rchar
		// against the du-derived source size instead.
		if exe == "tar" && isTarCreate(cmdStr) {
			return ProcIORead{Total: tarSourceTotal(cmdStr, workDir)}
		}
		strat := ProgressCmd{}
		// dd: derive expected byte count from count×bs so pipes / /dev/zero work.
		if exe == "dd" {
			strat.HintTotal = parseDDTotal(cmdStr)
		}
		return strat
	}

	// Generic: find the largest accessible input path and use its size as the
	// expected read total. This gives a real percentage for most single-file ops.
	if total := largestInputSize(cmdStr, workDir); total > 0 {
		return ProcIORead{Total: total}
	}
	return ProcIORead{Total: -1}
}

// ── 7-Zip ─────────────────────────────────────────────────────────────────────

// sevenZipStrategy returns the right progress strategy for a 7z/7za command.
//
// Compress (subcommand a/u): 7z reads every source file sequentially, so
// rchar converges toward the sum of source sizes — use ProcIORead with that total.
//
// Extract (subcommand x/e/d): 7z reads the entire archive off disk before
// expanding it, so rchar converges toward the archive size.
//
// List / test / info commands produce no meaningful byte progress → None.
func sevenZipStrategy(cmdStr, workDir string) Strategy {
	tokens := strings.Fields(cmdStr)
	if len(tokens) < 2 {
		return ProcIORead{Total: -1}
	}
	switch tokens[1] {
	case "a", "u": // add / update  (compress)
		return ProcIORead{Total: sevenZipSourceTotal(tokens, workDir)}
	case "x", "e", "d": // extract / extract-flat / delete
		return ProcIORead{Total: sevenZipArchiveSize(tokens, workDir)}
	}
	return None{}
}

// sevenZipSourceTotal sums the sizes of source paths in a `7z a` command.
// Layout: 7z a <flags…> <archive> <src1> <src2> …
func sevenZipSourceTotal(tokens []string, workDir string) int64 {
	if len(tokens) < 4 { // need at least: 7z a archive src
		return -1
	}
	var total int64
	archiveConsumed := false
	for _, tok := range tokens[2:] { // skip "7z" and subcommand
		if strings.HasPrefix(tok, "-") {
			continue
		}
		if !archiveConsumed {
			archiveConsumed = true // first positional = output archive
			continue
		}
		if sz := FileSize(expandPath(tok, workDir)); sz > 0 {
			total += sz
		}
	}
	if total == 0 {
		return -1
	}
	return total
}

// sevenZipArchiveSize returns the size of the archive in a `7z x/e` command.
// Layout: 7z x <flags…> <archive> …
func sevenZipArchiveSize(tokens []string, workDir string) int64 {
	for _, tok := range tokens[2:] {
		if strings.HasPrefix(tok, "-") {
			continue
		}
		return FileSize(expandPath(tok, workDir))
	}
	return -1
}

// ── rar / unrar ───────────────────────────────────────────────────────────────

// rarStrategy returns the right progress strategy for rar/unrar commands.
//
// Both rar and unrar print percentage updates to stderr using carriage returns
// (\r) for in-place overwrites.  The lineFeedWriter in exec/exec.go splits on
// both \n and \r so StdoutRegex receives those updates as individual lines.
//
// Strategy priority: StdoutRegex("(\d+)%") first (accurate when output is
// captured), ProcIORead as a reliable fallback when output is not parseable.
func rarStrategy(cmdStr, workDir string) Strategy {
	tokens := strings.Fields(cmdStr)
	re, _ := NewStdoutRegex(`(\d+)%`, 1) // always valid — pattern is a literal

	exe := cmdExe(cmdStr)
	if exe == "rar" && len(tokens) >= 2 {
		switch tokens[1] {
		case "a", "u", "f", "m": // add / update / freshen / move (compress)
			total := rarSourceTotal(tokens, workDir)
			return Composite{Strategies: []Strategy{re, ProcIORead{Total: total}}}
		case "x", "e": // extract
			total := rarArchiveSize(tokens, workDir)
			return Composite{Strategies: []Strategy{re, ProcIORead{Total: total}}}
		}
	}
	if exe == "unrar" && len(tokens) >= 2 {
		switch tokens[1] {
		case "x", "e", "p": // extract / extract-flat / print-to-stdout
			total := rarArchiveSize(tokens, workDir)
			return Composite{Strategies: []Strategy{re, ProcIORead{Total: total}}}
		}
	}
	// Unknown subcommand: best-effort
	return Composite{Strategies: []Strategy{re, ProcIORead{Total: -1}}}
}

// rarSourceTotal sums source sizes for `rar a archive.rar src…`.
// Layout: rar a <flags…> <archive> <src1> <src2> …
func rarSourceTotal(tokens []string, workDir string) int64 {
	if len(tokens) < 4 {
		return -1
	}
	var total int64
	archiveConsumed := false
	for _, tok := range tokens[2:] {
		if strings.HasPrefix(tok, "-") {
			continue
		}
		if !archiveConsumed {
			archiveConsumed = true
			continue
		}
		if sz := FileSize(expandPath(tok, workDir)); sz > 0 {
			total += sz
		}
	}
	if total == 0 {
		return -1
	}
	return total
}

// rarArchiveSize returns the size of the archive for `rar x/e` / `unrar x/e`.
func rarArchiveSize(tokens []string, workDir string) int64 {
	for _, tok := range tokens[2:] {
		if strings.HasPrefix(tok, "-") {
			continue
		}
		return FileSize(expandPath(tok, workDir))
	}
	return -1
}

// ── Shared helpers ────────────────────────────────────────────────────────────

// expandPath resolves ~ and relative paths.
func expandPath(p, workDir string) string {
	if strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return home + p[1:]
	}
	if !filepath.IsAbs(p) && workDir != "" {
		return filepath.Join(workDir, p)
	}
	return p
}

// coreutilsCmd is the set of commands the system `progress` utility can track.
// Derived from `progress --help` monitored-commands list.
var coreutilsCmd = map[string]bool{
	"cp": true, "mv": true, "dd": true, "tar": true, "bsdtar": true,
	"cat": true, "rsync": true, "scp": true,
	"grep": true, "fgrep": true, "egrep": true, "cut": true, "sort": true,
	"cksum": true, "md5sum": true,
	"sha1sum": true, "sha224sum": true, "sha256sum": true, "sha384sum": true, "sha512sum": true,
	"adb": true,
	"gzip": true, "gunzip": true, "zcat": true,
	"bzip2": true, "bunzip2": true, "bzcat": true,
	"xz": true, "unxz": true, "lzma": true, "unlzma": true, "lzcat": true,
	"zip": true, "unzip": true,
	"gpg": true,
	"coreutils": true, "split": true,
}

// cmdExe returns the basename of the first real executable in cmdStr,
// skipping env assignments and transparent wrappers (sudo, nice, ionice, time).
func cmdExe(cmdStr string) string {
	for _, tok := range strings.Fields(cmdStr) {
		if strings.Contains(tok, "=") {
			continue
		}
		switch tok {
		case "env", "nice", "ionice", "sudo", "time":
			continue
		}
		return filepath.Base(tok)
	}
	return ""
}

// largestInputSize scans cmdStr for path-like arguments and returns the size
// of the largest accessible one. Returns -1 if nothing found.
func largestInputSize(cmdStr, workDir string) int64 {
	tokens := cmdTokens(cmdStr)
	skipNext := false
	outputSinks := map[string]bool{
		">": true, ">>": true, "2>": true, "&>": true,
		"-o": true, "--output": true, "--out": true,
	}
	var largest int64 = -1
	for _, tok := range tokens {
		if skipNext {
			skipNext = false
			continue
		}
		if outputSinks[tok] {
			skipNext = true
			continue
		}
		if strings.HasPrefix(tok, "-") {
			continue
		}
		if sz := FileSize(expandPath(tok, workDir)); sz > largest {
			largest = sz
		}
	}
	return largest
}

// parseDDTotal extracts count×bs from a dd command string.
// Default block size is 512 bytes; returns -1 if count is absent.
func parseDDTotal(cmdStr string) int64 {
	var count int64 = -1
	bs := int64(512)
	for _, tok := range strings.Fields(cmdStr) {
		if rest, ok := strings.CutPrefix(tok, "count="); ok {
			if n, err := strconv.ParseInt(rest, 10, 64); err == nil && n > 0 {
				count = n
			}
		}
		if rest, ok := strings.CutPrefix(tok, "bs="); ok {
			if n := parseDDSize(rest); n > 0 {
				bs = n
			}
		}
	}
	if count > 0 {
		return count * bs
	}
	return -1
}

// parseDDSize parses a dd size string like "1M", "512k", or "4096" into bytes.
func parseDDSize(s string) int64 {
	if s == "" {
		return -1
	}
	mul := int64(1)
	switch s[len(s)-1] {
	case 'k', 'K':
		mul = 1 << 10
		s = s[:len(s)-1]
	case 'M':
		mul = 1 << 20
		s = s[:len(s)-1]
	case 'G':
		mul = 1 << 30
		s = s[:len(s)-1]
	case 'T':
		mul = 1 << 40
		s = s[:len(s)-1]
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return -1
	}
	return n * mul
}

// isTarCreate reports whether cmdStr is a tar command in create mode.
func isTarCreate(cmdStr string) bool {
	for _, tok := range strings.Fields(cmdStr) {
		switch tok {
		case "--create":
			return true
		case "--extract", "--get", "--list":
			return false
		}
		if !strings.HasPrefix(tok, "-") {
			continue
		}
		flags := strings.TrimLeft(tok, "-")
		if strings.ContainsAny(flags, "xt") {
			return false
		}
		if strings.Contains(flags, "c") {
			return true
		}
	}
	return false
}

// tarSourceTotal estimates total input bytes for a tar create command by
// running du -sb --apparent-size on the source paths.
func tarSourceTotal(cmdStr, workDir string) int64 {
	tokens := strings.Fields(cmdStr)
	skipNext := false
	outfileConsumed := false
	var sources []string

	for i, tok := range tokens {
		if i == 0 {
			continue // skip "tar"
		}
		if skipNext {
			skipNext = false
			outfileConsumed = true
			continue
		}
		switch {
		case tok == "-f" || tok == "--file":
			skipNext = true
		case strings.HasPrefix(tok, "--file="):
			outfileConsumed = true
		case strings.HasPrefix(tok, "-"):
			if strings.Contains(strings.TrimLeft(tok, "-"), "f") {
				skipNext = true // next token is the output file
			}
		case !outfileConsumed:
			outfileConsumed = true // first positional non-flag = output file
		default:
			sources = append(sources, tok)
		}
	}
	if len(sources) == 0 {
		return -1
	}

	expanded := make([]string, 0, len(sources))
	for _, s := range sources {
		expanded = append(expanded, expandPath(s, workDir))
	}

	args := append([]string{"-sb", "--apparent-size"}, expanded...)
	out, err := exec.Command("du", args...).Output()
	if err != nil {
		return -1
	}
	var total int64
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if fields := strings.Fields(line); len(fields) >= 1 {
			if n, err := strconv.ParseInt(fields[0], 10, 64); err == nil && n > 0 {
				total += n
			}
		}
	}
	return total
}

// cmdTokens splits a shell command into whitespace-separated tokens with basic
// quoting support, skipping the first token (the executable name).
func cmdTokens(s string) []string {
	var tokens []string
	var cur strings.Builder
	inS, inD := false, false
	for _, ch := range s {
		switch {
		case ch == '\'' && !inD:
			inS = !inS
		case ch == '"' && !inS:
			inD = !inD
		case (ch == ' ' || ch == '\t') && !inS && !inD:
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
	if len(tokens) > 0 {
		tokens = tokens[1:]
	}
	return tokens
}

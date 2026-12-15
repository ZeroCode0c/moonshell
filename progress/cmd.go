package progress

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// ProgressCmd is a Strategy that delegates to the system `progress` utility.
// It works for any coreutils / common tool that progress knows about:
// cp, mv, dd, tar, gzip, bzip2, xz, rsync, grep, sort, split, sha*sum, …
//
// For pipeline commands (dd ... | dd ...) bash stays alive as the parent and
// forks children for each pipeline stage. We probe the given PID first, then
// fall back to its direct children so pipelines are covered too.
//
// HintTotal is an optional total byte count to use when progress cannot detect
// a trackable file (e.g. dd reading from /dev/zero into a pipe). When set and
// the rchar fallback fires, percentage is computed against HintTotal.
type ProgressCmd struct {
	HintTotal int64
}

// reProgressLine matches the data line from `progress -p PID`:
//
//	42.0% (2.10GB / 5.00GB) 234.5MB/s remaining 0:00:12
//	 0.0% (0 / 1000 MiB)   ← done=0 has no unit; unit group is optional
var reProgressLine = regexp.MustCompile(
	`([\d.]+)%\s+\(\s*([\d.]+)(?:\s*([KMGTP]i?B?))?\s*/\s*([\d.]+)\s*([KMGTP]i?B?)\s*\)`,
)

func (p ProgressCmd) Measure(pid int) (done, total int64) {
	children := childPIDs(pid)
	// Build the arg list: given pid + its direct children (pipeline stages).
	pids := append([]int{pid}, children...)
	args := make([]string, 0, len(pids)*2)
	for _, id := range pids {
		args = append(args, "-p", strconv.Itoa(id))
	}

	// rcharMax returns the largest rchar value across the process group.
	rcharMax := func() int64 {
		targets := children
		if len(targets) == 0 {
			targets = []int{pid}
		}
		var max int64
		for _, id := range targets {
			if r := procIOField(id, "rchar:"); r > max {
				max = r
			}
		}
		return max
	}

	out, err := exec.Command("progress", args...).Output()
	if err == nil && len(out) > 0 {
		for _, line := range strings.Split(string(out), "\n") {
			m := reProgressLine.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			doneF, _ := strconv.ParseFloat(m[2], 64)
			totalF, _ := strconv.ParseFloat(m[4], 64)
			progressDone := int64(doneF * parseUnit(m[3]))
			progressTotal := int64(totalF * parseUnit(m[5]))

			if progressDone > 0 {
				return progressDone, progressTotal
			}
			// progress knows the total but reports done=0: the command is using
			// copy_file_range / mmap which doesn't advance the fd seek position,
			// so progress can't track bytes read. Use rchar as a proxy while
			// keeping progress's total so we can still show a real percentage.
			if progressTotal > 0 {
				if r := rcharMax(); r > 0 {
					if r > progressTotal {
						r = progressTotal
					}
					return r, progressTotal
				}
			}
		}
	}

	// progress found no regular files (pipes, /dev/zero, /dev/null, etc.).
	// Fall back to the largest rchar across child processes. When HintTotal is
	// set (e.g. computed from dd count×bs), use it so we show a percentage
	// instead of raw bytes.
	if r := rcharMax(); r > 0 {
		total := p.HintTotal
		if total > 0 && r > total {
			r = total
		}
		if total <= 0 {
			total = -1 // package-wide invariant: -1 means "unknown", never 0
		}
		return r, total
	}
	return -1, -1
}

// childPIDs returns the direct children of ppid.
// Fast path: /proc/<ppid>/task/<ppid>/children (requires CONFIG_PROC_CHILDREN).
// Fallback: scans /proc/*/status for matching PPid field.
func childPIDs(ppid int) []int {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/task/%d/children", ppid, ppid))
	if err == nil {
		var pids []int
		for _, f := range strings.Fields(string(data)) {
			if n, e := strconv.Atoi(f); e == nil {
				pids = append(pids, n)
			}
		}
		return pids
	}
	// Fallback: walk /proc and check PPid in each status file.
	entries, _ := os.ReadDir("/proc")
	var pids []int
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		child, err := strconv.Atoi(e.Name())
		if err != nil || child == ppid {
			continue
		}
		status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", child))
		if err != nil {
			continue
		}
		for _, line := range strings.SplitN(string(status), "\n", 20) {
			if strings.HasPrefix(line, "PPid:") {
				f := strings.Fields(line)
				if len(f) == 2 {
					if parent, e := strconv.Atoi(f[1]); e == nil && parent == ppid {
						pids = append(pids, child)
					}
				}
				break
			}
		}
	}
	return pids
}

// parseUnit converts a size suffix to its byte multiplier.
// progress uses binary units (1 kB = 1024), with or without the 'i'.
func parseUnit(u string) float64 {
	switch strings.ToUpper(strings.TrimSuffix(strings.TrimSuffix(u, "B"), "i")) {
	case "K":
		return 1 << 10
	case "M":
		return 1 << 20
	case "G":
		return 1 << 30
	case "T":
		return 1 << 40
	case "P":
		return 1 << 50
	}
	return 1 // plain bytes
}

// IsAvailable returns true if the `progress` binary exists in PATH.
func IsAvailable() bool {
	_, err := exec.LookPath("progress")
	return err == nil
}

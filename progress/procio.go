package progress

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type ProcIORead struct{ Total int64 }
type ProcIOWrite struct{ Total int64 }

// rchar counts ALL bytes returned from read() — includes page cache.
// read_bytes only counts actual disk I/O, so cached files show 0. Use rchar.
func (p ProcIORead) Measure(pid int) (int64, int64)  { return procIOField(pid, "rchar:"), p.Total }
func (p ProcIOWrite) Measure(pid int) (int64, int64) { return procIOField(pid, "wchar:"), p.Total }

func procIOField(pid int, field string) int64 {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/io", pid))
	if err != nil {
		return 0
	}
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, field) {
			parts := strings.Fields(line)
			if len(parts) == 2 {
				n, _ := strconv.ParseInt(parts[1], 10, 64)
				return n
			}
		}
	}
	return 0
}

// FileSize returns the recursive byte size of path.
func FileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return -1
	}
	if !info.IsDir() {
		return info.Size()
	}
	var total int64
	_ = filepath.Walk(path, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			total += fi.Size()
		}
		return nil
	})
	return total
}

// FileGrowth tracks how large a destination file has grown vs an expected total.
type FileGrowth struct {
	Path  string
	Total int64
}

func (f FileGrowth) Measure(_ int) (int64, int64) {
	info, err := os.Stat(f.Path)
	if err != nil {
		return 0, f.Total
	}
	return info.Size(), f.Total
}

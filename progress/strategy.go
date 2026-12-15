// Package progress provides strategies for measuring how far a shell process
// has progressed. Each strategy implements the Strategy interface and returns
// (done, total) byte counts; total=-1 means the total is unknown (spinner).
//
// Available strategies:
//
//   - [ProcIORead] / [ProcIOWrite]  poll /proc/<pid>/io for bytes read/written
//   - [FileGrowth]                  watch a destination file grow toward a known size
//   - [StdoutRegex]                 parse a percentage from the process's stdout/stderr
//   - [ProgressCmd]                 delegate to the system `progress` utility (coreutils)
//   - [Composite]                   try strategies in order; use first with done > 0
//   - [None]                        indeterminate spinner (no progress data available)
//
// Call [ForCommand] to select the best strategy automatically from a command
// string. Manual override is possible via [store.ProgressCfg] in the task.
package progress

// Strategy names used in store.ProgressCfg.Strategy.
// Centralised here so fromCfg (auto.go) and any future UI config editor share
// the same identifiers.
const (
	StrategyProcIORead  = "proc_io_read"
	StrategyProcIOWrite = "proc_io_write"
	StrategyFileGrowth  = "file_growth"
	StrategyStdoutRegex = "stdout_regex"
	StrategyNone        = "none"
)

// Strategy measures how far a running process has progressed.
// done and total are in bytes; total=-1 means unknown.
type Strategy interface {
	Measure(pid int) (done, total int64)
}

// LineFeeder is implemented by strategies that parse process output line by line.
type LineFeeder interface {
	Feed(line string)
}

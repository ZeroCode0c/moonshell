package tasklog

import (
	"bytes"
	"os"
	"sync"
)

// LogRingCapacity is the number of lines kept in memory per task.
// tui/model.go uses the same value to cap its own log slice.
const LogRingCapacity = 500

// Line is a parsed log line delivered to subscribers.
type Line struct {
	TaskID string
	Text   string // may carry the task's own ANSI SGR codes verbatim (see exec.Run's pty)
}

// Writer is an io.Writer that fans bytes to a file and a broadcast callback.
// It buffers incomplete lines and only flushes complete ones to the callback.
// Tasks run behind a pty (see exec.Run) with stdout and stderr merged into a
// single stream — real terminal output, colours included — so there is only
// ever one Writer per task; there is no separate "out"/"err" tagging anymore.
type Writer struct {
	mu        sync.Mutex
	file      *os.File
	taskID    string
	buf       []byte
	broadcast func(Line)
}

func NewWriter(taskID, path string, broadcast func(Line)) (*Writer, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return nil, err
	}
	return &Writer{
		file:      f,
		taskID:    taskID,
		broadcast: broadcast,
	}, nil
}

func (w *Writer) Write(p []byte) (n int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	n, err = w.file.Write(p)
	if err != nil {
		return
	}

	w.buf = append(w.buf, p...)
	for {
		idx := bytes.IndexByte(w.buf, '\n')
		if idx < 0 {
			break
		}
		// The pty's line discipline translates \n -> \r\n on the way out
		// (standard terminal ONLCR behavior — see exec.Run), so every line
		// here has a trailing \r; trim it for display. The on-disk file
		// above already got the raw bytes as-is, \r included.
		line := bytes.TrimSuffix(w.buf[:idx], []byte("\r"))
		w.buf = w.buf[idx+1:]
		if w.broadcast != nil {
			w.broadcast(Line{TaskID: w.taskID, Text: string(line)})
		}
	}
	return
}

func (w *Writer) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	// flush remaining buffer as a partial line
	if len(w.buf) > 0 {
		line := bytes.TrimSuffix(w.buf, []byte("\r"))
		if w.broadcast != nil {
			w.broadcast(Line{TaskID: w.taskID, Text: string(line)})
		}
		w.buf = nil
	}
	_ = w.file.Close()
}

package tasklog

import (
	"bytes"
	"os"
	"sync"
)

// Line is a parsed log line delivered to subscribers.
type Line struct {
	TaskID string
	Stream string // "out" | "err"
	Text   string
}

// Writer is an io.Writer that fans bytes to a file, a ring buffer, and a broadcast callback.
// It buffers incomplete lines and only flushes complete ones to the ring/broadcast.
type Writer struct {
	mu        sync.Mutex
	file      *os.File
	ring      *Ring
	stream    string
	taskID    string
	buf       []byte
	broadcast func(Line)
}

func NewWriter(taskID, stream, path string, broadcast func(Line)) (*Writer, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return nil, err
	}
	return &Writer{
		file:      f,
		ring:      NewRing(500),
		stream:    stream,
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
		line := string(w.buf[:idx])
		w.buf = w.buf[idx+1:]
		w.ring.Push(line)
		if w.broadcast != nil {
			w.broadcast(Line{TaskID: w.taskID, Stream: w.stream, Text: line})
		}
	}
	return
}

func (w *Writer) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	// flush remaining buffer as a partial line
	if len(w.buf) > 0 {
		line := string(w.buf)
		w.ring.Push(line)
		if w.broadcast != nil {
			w.broadcast(Line{TaskID: w.taskID, Stream: w.stream, Text: line})
		}
		w.buf = nil
	}
	_ = w.file.Close()
}

func (w *Writer) Ring() *Ring { return w.ring }

package tasklog

import (
	"path/filepath"
	"testing"
)

func TestWriter_TrimsPtyCarriageReturn(t *testing.T) {
	// The pty's line discipline turns every \n into \r\n on the way out
	// (ONLCR) — see exec.Run's doc comment. The broadcast Line.Text must not
	// carry that trailing \r, or it shows up as a stray control character in
	// the TUI's log pane.
	var got []Line
	w, err := NewWriter("t1", filepath.Join(t.TempDir(), "log"), func(l Line) {
		got = append(got, l)
	})
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	defer w.Close()

	if _, err := w.Write([]byte("hello\r\nworld\r\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if len(got) != 2 || got[0].Text != "hello" || got[1].Text != "world" {
		t.Errorf("got = %+v, want [hello world] with no trailing \\r", got)
	}
}

func TestWriter_PreservesANSICodes(t *testing.T) {
	var got []Line
	w, err := NewWriter("t1", filepath.Join(t.TempDir(), "log"), func(l Line) {
		got = append(got, l)
	})
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	defer w.Close()

	colored := "\x1b[31mred text\x1b[0m\r\n"
	if _, err := w.Write([]byte(colored)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	want := "\x1b[31mred text\x1b[0m"
	if len(got) != 1 || got[0].Text != want {
		t.Errorf("got = %+v, want a single line %q (ANSI intact, \\r\\n trimmed)", got, want)
	}
}

func TestWriter_FlushesPartialLineOnClose(t *testing.T) {
	var got []Line
	w, err := NewWriter("t1", filepath.Join(t.TempDir(), "log"), func(l Line) {
		got = append(got, l)
	})
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}

	if _, err := w.Write([]byte("no trailing newline")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got a broadcast before Close: %+v", got)
	}
	w.Close()
	if len(got) != 1 || got[0].Text != "no trailing newline" {
		t.Errorf("got = %+v, want the partial line flushed on Close", got)
	}
}

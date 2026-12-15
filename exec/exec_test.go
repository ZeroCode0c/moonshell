package exec

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestShellArgs(t *testing.T) {
	cases := []struct {
		shell string
		want  []string
	}{
		{"/bin/bash", []string{"-i", "-l", "-c", "echo hi"}},
		{"/usr/bin/zsh", []string{"-i", "-l", "-c", "echo hi"}},
		{"zsh", []string{"-i", "-l", "-c", "echo hi"}},
		{"/bin/sh", []string{"-c", "echo hi"}},
		{"/usr/bin/dash", []string{"-c", "echo hi"}},
		{"/usr/bin/fish", []string{"-c", "echo hi"}},
	}
	for _, c := range cases {
		t.Run(c.shell, func(t *testing.T) {
			got := ShellArgs(c.shell, "echo hi")
			if len(got) != len(c.want) {
				t.Fatalf("ShellArgs(%q) = %v, want %v", c.shell, got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("ShellArgs(%q) = %v, want %v", c.shell, got, c.want)
				}
			}
		})
	}
}

func TestResolveShell(t *testing.T) {
	t.Run("explicit task.Shell always wins", func(t *testing.T) {
		if got := ResolveShell("/custom/shell"); got != "/custom/shell" {
			t.Errorf("ResolveShell(explicit) = %q, want /custom/shell", got)
		}
	})

	t.Run("falls back to the OS login shell, not a hardcoded path", func(t *testing.T) {
		got := ResolveShell("")
		if got == "" {
			t.Fatal("ResolveShell(\"\") returned empty")
		}
		// On any machine with `getent`, this must match the passwd entry —
		// not just $SHELL, which can go stale on a long-running daemon.
		want := loginShell()
		// /bin/bash is a fine answer when it really is the login shell (CI
		// runners, most distros); it must just never be a hardcoded guess,
		// since it doesn't exist on NixOS.
		if got == "/bin/bash" && want != "/bin/bash" && os.Getenv("SHELL") != "/bin/bash" {
			t.Error("ResolveShell(\"\") must not hardcode /bin/bash — it doesn't exist on NixOS")
		}
		if want != "" && got != want {
			t.Errorf("ResolveShell(\"\") = %q, want login shell %q", got, want)
		}
	})
}

func TestLoginShell(t *testing.T) {
	sh := loginShell()
	if sh == "" {
		t.Skip("getent unavailable in this environment")
	}
	if !filepath.IsAbs(sh) {
		t.Errorf("loginShell() = %q, want an absolute path", sh)
	}
}

func TestBashJobControlNoise(t *testing.T) {
	cases := []struct {
		line string
		want bool
	}{
		{"bash: no job control in this shell", true},
		{"bash: cannot set terminal process group (12345): Inappropriate ioctl for device", true},
		{"bash: cannot set terminal process group (1): Operation not permitted", true},
		{"hello world", false},
		{"bash: command not found", false},
		{"", false},
	}
	for _, c := range cases {
		if got := bashJobControlNoise(c.line); got != c.want {
			t.Errorf("bashJobControlNoise(%q) = %v, want %v", c.line, got, c.want)
		}
	}
}

func TestBashNoiseFilter_DropsOnlyKnownStartupLines(t *testing.T) {
	var out bytes.Buffer
	w := &bashNoiseFilter{dst: &out}

	// Both noise lines arrive in one Write, immediately followed by real output.
	_, err := w.Write([]byte("bash: no job control in this shell\nbash: cannot set terminal process group (99): Inappropriate ioctl for device\nreal output line 1\nreal output line 2\n"))
	if err != nil {
		t.Fatalf("Write: %v", err)
	}

	got := out.String()
	want := "real output line 1\nreal output line 2\n"
	if got != want {
		t.Errorf("filtered output = %q, want %q", got, want)
	}
}

func TestBashNoiseFilter_HandlesPtyCRLF(t *testing.T) {
	// Real pty output (see exec.Run) translates \n -> \r\n (ONLCR), so the
	// noise lines actually arrive as "...shell\r\n", not "...shell\n" —
	// regression test for the exact-string comparison missing them because
	// of the trailing \r that comes from a genuine pty run.
	var out bytes.Buffer
	w := &bashNoiseFilter{dst: &out}

	_, err := w.Write([]byte("bash: no job control in this shell\r\nbash-noise-check\r\n"))
	if err != nil {
		t.Fatalf("Write: %v", err)
	}

	got := out.String()
	want := "bash-noise-check\r\n"
	if got != want {
		t.Errorf("filtered output = %q, want %q", got, want)
	}
}

func TestBashNoiseFilter_PassthroughAfterFirstTwoLines(t *testing.T) {
	var out bytes.Buffer
	w := &bashNoiseFilter{dst: &out}

	// Two ordinary lines (not noise) consume the filter's budget...
	_, _ = w.Write([]byte("line one\nline two\n"))
	// ...so a later line that happens to match the noise text verbatim must
	// NOT be dropped — the filter only inspects the first two lines ever.
	_, _ = w.Write([]byte("bash: no job control in this shell\n"))

	want := "line one\nline two\nbash: no job control in this shell\n"
	if out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
}

func TestBashNoiseFilter_PartialWritesAcrossCalls(t *testing.T) {
	var out bytes.Buffer
	w := &bashNoiseFilter{dst: &out}

	// The noise line arrives split across two Write calls, as a real pipe might.
	_, _ = w.Write([]byte("bash: no job control in "))
	_, _ = w.Write([]byte("this shell\nhello\n"))

	want := "hello\n"
	if out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
}

func TestWrapBashStartupNoise_OnlyWrapsBash(t *testing.T) {
	var out bytes.Buffer
	if w := wrapBashStartupNoise("/usr/bin/zsh", &out); w != io.Writer(&out) {
		t.Error("zsh should not be wrapped")
	}
	if w := wrapBashStartupNoise("/bin/bash", &out); w == io.Writer(&out) {
		t.Error("bash should be wrapped")
	}
}

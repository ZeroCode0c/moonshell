package daemon

import (
	"errors"
	"testing"
)

func TestClassifySudoOutput(t *testing.T) {
	cases := []struct {
		name string
		out  string
		err  error
		want string
	}{
		{"no error means cached credentials are valid", "", nil, SudoOK},
		{"password prompt", "[sudo] password for user: ", errors.New("exit status 1"), SudoRequired},
		{"no tty", "sudo: a password is required\nsudo: no tty present and no askpass program specified", errors.New("exit status 1"), SudoRequired},
		{"a terminal is required", "sudo: a terminal is required to read the password", errors.New("exit status 1"), SudoRequired},
		{"case insensitive match", "SUDO: A PASSWORD IS REQUIRED", errors.New("exit status 1"), SudoRequired},
		{"command not found", "sh: sudo: command not found", errors.New("exit status 127"), SudoUnavailable},
		{"not in sudoers", "user is not in the sudoers file. this incident will be reported.", errors.New("exit status 1"), SudoUnavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := classifySudoOutput([]byte(c.out), c.err); got != c.want {
				t.Errorf("classifySudoOutput(%q) = %q, want %q", c.out, got, c.want)
			}
		})
	}
}

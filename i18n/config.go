package i18n

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ConfigFile is where the chosen language is saved:
// $XDG_CONFIG_HOME/moonshell/config.json (default ~/.config/moonshell).
func ConfigFile() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "moonshell", "config.json")
}

func loadConfig() map[string]any {
	cfg := map[string]any{}
	data, err := os.ReadFile(ConfigFile())
	if err != nil {
		return cfg
	}
	if json.Unmarshal(data, &cfg) != nil || cfg == nil {
		return map[string]any{}
	}
	return cfg
}

func writeConfig(cfg map[string]any) error {
	path := ConfigFile()
	if len(cfg) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Saved returns the language saved in ConfigFile(), or "".
func Saved() string {
	s, _ := loadConfig()["lang"].(string)
	return s
}

// Save stores code as the preferred language (other settings are kept).
func Save(code string) error {
	cfg := loadConfig()
	cfg["lang"] = code
	return writeConfig(cfg)
}

// Reset forgets the saved language; it will be asked again on the next
// interactive start.
func Reset() error {
	cfg := loadConfig()
	delete(cfg, "lang")
	return writeConfig(cfg)
}

// NeedsFirstRunPrompt reports whether to ask for the language: only in an
// interactive terminal, with nothing saved and no MOONSHELL_LANG. It never
// asks without a terminal, so scripts and services can't hang on it.
func NeedsFirstRunPrompt() bool {
	if os.Getenv("MOONSHELL_LANG") != "" || Saved() != "" {
		return false
	}
	return isTerminal(os.Stdin) && isTerminal(os.Stderr)
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// FirstRunPrompt asks which language to use (suggesting the system's), saves
// the answer and activates it. EOF or three invalid answers keep the
// suggestion without saving it, so the question comes back next time.
func FirstRunPrompt(in io.Reader, out io.Writer) string {
	codes := Available()
	names := Names()
	def := SystemLang(os.Getenv)
	if def == "" {
		def = Base
	}
	SetLang(def) // ask in the system's language

	fmt.Fprintln(out, T("setup.title"))
	for i, c := range codes {
		mark := ""
		if c == def {
			mark = "  ←"
		}
		fmt.Fprintf(out, "  %d) %s (%s)%s\n", i+1, names[c], c, mark)
	}
	r := bufio.NewReader(in)
	for try := 0; try < 3; try++ {
		fmt.Fprint(out, T("setup.choose", "n", len(codes), "default", names[def]))
		line, err := r.ReadString('\n')
		answer := strings.TrimSpace(line)
		if err != nil && answer == "" {
			fmt.Fprintln(out)
			return def
		}
		code := ""
		switch n, convErr := strconv.Atoi(answer); {
		case answer == "":
			code = def
		case convErr == nil && n >= 1 && n <= len(codes):
			code = codes[n-1]
		default:
			code = Match(answer)
			for c, name := range names {
				if code == "" && strings.EqualFold(name, answer) {
					code = c
				}
			}
		}
		if code != "" {
			SetLang(code)
			if err := Save(code); err != nil {
				fmt.Fprintln(out, T("lang.save_failed", "err", err))
			} else {
				fmt.Fprintln(out, T("setup.saved", "name", names[code], "path", ConfigFile()))
			}
			fmt.Fprintln(out)
			return code
		}
		fmt.Fprintln(out, T("setup.invalid", "answer", answer))
	}
	return def
}

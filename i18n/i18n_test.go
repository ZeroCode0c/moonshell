package i18n

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

func vars(t text) []string {
	seen := map[string]bool{}
	for _, s := range []string{t.one, t.other} {
		for _, m := range placeholder.FindAllStringSubmatch(s, -1) {
			seen[m[1]] = true
		}
	}
	out := make([]string, 0, len(seen))
	for v := range seen {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// Every catalog must have exactly the base keys, with the same {variables}.
func TestCatalogsMatchBase(t *testing.T) {
	for _, code := range Available() {
		if code == Base {
			continue
		}
		c, err := load(code)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range base {
			tr, ok := c[k]
			if !ok {
				t.Errorf("%s.json: missing key %q", code, k)
				continue
			}
			if tr.other == "" {
				t.Errorf("%s.json: %q is empty", code, k)
			}
			if got, want := strings.Join(vars(tr), ","), strings.Join(vars(v), ","); got != want {
				t.Errorf("%s.json: %q uses {%s}, base uses {%s}", code, k, got, want)
			}
		}
		for k := range c {
			if _, ok := base[k]; !ok {
				t.Errorf("%s.json: key %q is not in %s.json", code, k, Base)
			}
		}
	}
}

// Every literal key passed to i18n.T in the code must exist in the base catalog.
func TestKeysUsedInCodeExist(t *testing.T) {
	call := regexp.MustCompile(`i18n\.T\("([^"]+)"`)
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "dist") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range call.FindAllStringSubmatch(string(src), -1) {
			key := m[1]
			if strings.HasSuffix(key, ".") || strings.HasSuffix(key, "_") { // dynamic: "status." + s.String()
				continue
			}
			if _, ok := base[key]; !ok {
				t.Errorf("%s: key %q not in %s.json", path, key, Base)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMatch(t *testing.T) {
	cases := map[string]string{
		"es":          "es",
		"es_ES.UTF-8": "es",
		"es-MX":       "es",
		"ES":          "es",
		"en_US.UTF-8": "en",
		"C":           "",
		"POSIX":       "",
		"xx_YY":       "",
		"":            "",
	}
	for in, want := range cases {
		if got := Match(in); got != want {
			t.Errorf("Match(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResolvePriority(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }

	if code, src := Resolve(getenv); code != Base || src != SourceDefault {
		t.Fatalf("empty env: got %s/%s", code, src)
	}
	env["LANG"] = "es_ES.UTF-8"
	if code, src := Resolve(getenv); code != "es" || src != SourceSystem {
		t.Fatalf("LANG: got %s/%s", code, src)
	}
	env["LC_ALL"] = "C" // first non-empty POSIX variable wins, even if unknown
	if code, src := Resolve(getenv); code != Base || src != SourceDefault {
		t.Fatalf("LC_ALL=C: got %s/%s", code, src)
	}
	if err := Save("es"); err != nil {
		t.Fatal(err)
	}
	if code, src := Resolve(getenv); code != "es" || src != SourceConfig {
		t.Fatalf("saved: got %s/%s", code, src)
	}
	env["MOONSHELL_LANG"] = "en"
	if code, src := Resolve(getenv); code != "en" || src != SourceEnv {
		t.Fatalf("MOONSHELL_LANG: got %s/%s", code, src)
	}
	if err := Reset(); err != nil {
		t.Fatal(err)
	}
	if Saved() != "" {
		t.Fatal("Reset did not forget the language")
	}
}

func TestTPluralsPlaceholdersAndFallback(t *testing.T) {
	defer SetLang(Base)
	if !SetLang("es") {
		t.Fatal("es catalog missing")
	}
	if got := T("footer.debug_above", "n", 1); got != "(1 línea arriba)" {
		t.Errorf("plural one: %q", got)
	}
	if got := T("footer.debug_above", "n", 3); got != "(3 líneas arriba)" {
		t.Errorf("plural other: %q", got)
	}
	if got := T("no.such.key"); got != "no.such.key" {
		t.Errorf("missing key should return the key, got %q", got)
	}
	if SetLang("xx") || Lang() != "es" {
		t.Error("SetLang with an unknown code must fail and keep the language")
	}
	// Only the variables passed in are replaced.
	if got := T("warn.env_unset", "name", "FOO"); got != "$FOO no está definida" {
		t.Errorf("placeholder: %q", got)
	}
}

func TestFirstRunPrompt(t *testing.T) {
	defer SetLang(Base)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LANG", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	var out strings.Builder
	idx := sort.SearchStrings(Available(), "es") + 1
	code := FirstRunPrompt(strings.NewReader("nope\n"+string(rune('0'+idx))+"\n"), &out)
	if code != "es" || Saved() != "es" || Lang() != "es" {
		t.Fatalf("got code=%s saved=%s lang=%s\n%s", code, Saved(), Lang(), out.String())
	}
	if !strings.Contains(out.String(), "nope") {
		t.Errorf("invalid answer not reported:\n%s", out.String())
	}
}

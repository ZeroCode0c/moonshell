// Package i18n holds moonshell's user-facing text catalogs and looks strings
// up by key.
//
// Catalogs live next to this file as <code>.json (en.json is the base and the
// fallback for any missing key) and are embedded into the binary, so a
// release build needs no extra files. The format matches the one used by
// Relay: a flat object of "dotted.key": "text" pairs, where a text may contain
// {name} placeholders and may instead be a plural object such as
// {"one": "{n} task", "other": "{n} tasks"}. Keys starting with "_meta." are
// catalog metadata (e.g. "_meta.name", the language's own name).
//
// Which language (first match wins), resolved by Init:
//
//  1. MOONSHELL_LANG      one-off override (e.g. in a script)
//  2. the saved setting   $XDG_CONFIG_HOME/moonshell/config.json, written by
//     the first-run question or by `moonshell lang CODE`
//  3. the system's        LC_ALL, LC_MESSAGES, LANG (POSIX precedence)
//  4. English
//
// Until Init is called the base language (English) is active, which keeps
// tests deterministic regardless of the developer's locale.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
)

// Base is the language every other catalog falls back to.
const Base = "en"

//go:embed *.json
var files embed.FS

// text is one catalog entry. A plain string is stored in other only.
type text struct {
	one, other string
}

func (t *text) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		t.other = s
		return nil
	}
	var p struct {
		One   string `json:"one"`
		Other string `json:"other"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	t.one, t.other = p.One, p.Other
	return nil
}

type catalog map[string]text

var (
	mu      sync.RWMutex
	base    = mustLoad(Base)
	active  = base
	current = Base
)

func load(code string) (catalog, error) {
	data, err := files.ReadFile(code + ".json")
	if err != nil {
		return nil, err
	}
	var c catalog
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("i18n/%s.json: %w", code, err)
	}
	return c, nil
}

func mustLoad(code string) catalog {
	c, err := load(code)
	if err != nil {
		panic(err)
	}
	return c
}

// Available returns the codes of all embedded catalogs, sorted.
func Available() []string {
	entries, _ := files.ReadDir(".")
	var codes []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			codes = append(codes, strings.TrimSuffix(e.Name(), ".json"))
		}
	}
	sort.Strings(codes)
	return codes
}

// Lang returns the code of the active language.
func Lang() string {
	mu.RLock()
	defer mu.RUnlock()
	return current
}

// SetLang activates the catalog for code (e.g. "es"). It reports false and
// leaves the active language unchanged if no such catalog exists.
func SetLang(code string) bool {
	if code == Base {
		mu.Lock()
		active, current = base, Base
		mu.Unlock()
		return true
	}
	c, err := load(path.Base(code))
	if err != nil {
		return false
	}
	mu.Lock()
	active, current = c, code
	mu.Unlock()
	return true
}

// Init activates the resolved language (see the package doc) and returns
// its code.
func Init() string {
	code, _ := Resolve(os.Getenv)
	SetLang(code)
	return Lang()
}

// Source says where the active language came from.
type Source string

const (
	SourceEnv     Source = "env"     // MOONSHELL_LANG
	SourceConfig  Source = "config"  // saved in ConfigFile()
	SourceSystem  Source = "system"  // LC_ALL / LC_MESSAGES / LANG
	SourceDefault Source = "default" // nothing matched: English
)

// Resolve returns the language to use and where it came from.
func Resolve(getenv func(string) string) (string, Source) {
	if code := Match(getenv("MOONSHELL_LANG")); code != "" {
		return code, SourceEnv
	}
	if code := Match(Saved()); code != "" {
		return code, SourceConfig
	}
	if code := SystemLang(getenv); code != "" {
		return code, SourceSystem
	}
	return Base, SourceDefault
}

// SystemLang returns the catalog matching the POSIX locale variables, or "".
// The first non-empty variable decides, as in POSIX; "C" and "POSIX" match
// nothing.
func SystemLang(getenv func(string) string) string {
	for _, v := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if val := getenv(v); val != "" {
			return Match(val)
		}
	}
	return ""
}

// Match turns a locale or tag such as "es_AR.UTF-8", "es-MX" or "ES" into
// the code of an embedded catalog ("es"), or "" if there is none.
func Match(tag string) string {
	l := strings.ToLower(strings.TrimSpace(tag))
	if i := strings.IndexAny(l, ".@"); i >= 0 {
		l = l[:i]
	}
	l = strings.ReplaceAll(l, "_", "-")
	if l == "" {
		return ""
	}
	have := map[string]bool{}
	for _, c := range Available() {
		have[c] = true
	}
	if have[l] {
		return l
	}
	if i := strings.IndexByte(l, '-'); i > 0 && have[l[:i]] {
		return l[:i]
	}
	return ""
}

// Names returns each embedded language's own name ("_meta.name"), by code.
func Names() map[string]string {
	out := map[string]string{}
	for _, code := range Available() {
		name := code
		if c, err := load(code); err == nil && c["_meta.name"].other != "" {
			name = c["_meta.name"].other
		}
		out[code] = name
	}
	return out
}

// T returns the text for key in the active language, falling back to the
// base catalog and finally to the key itself. args are name/value pairs that
// fill {name} placeholders; a numeric "n" also selects the plural form.
//
//	i18n.T("cmd.use_template", "n", 3) // "use template…  (3 saved)"
func T(key string, args ...any) string {
	mu.RLock()
	t, ok := active[key]
	mu.RUnlock()
	if !ok {
		if t, ok = base[key]; !ok {
			return key
		}
	}

	s := t.other
	if t.one != "" {
		for i := 0; i+1 < len(args); i += 2 {
			if name, _ := args[i].(string); name == "n" && isOne(args[i+1]) {
				s = t.one
			}
		}
	}
	if len(args) < 2 || !strings.Contains(s, "{") {
		return s
	}
	pairs := make([]string, 0, len(args))
	for i := 0; i+1 < len(args); i += 2 {
		pairs = append(pairs, "{"+fmt.Sprint(args[i])+"}", fmt.Sprint(args[i+1]))
	}
	return strings.NewReplacer(pairs...).Replace(s)
}

// isOne implements the "one" plural category shared by English and Spanish.
// Languages with richer CLDR plural rules would extend this.
func isOne(v any) bool {
	switch n := v.(type) {
	case int:
		return n == 1
	case int64:
		return n == 1
	case uint:
		return n == 1
	case float64:
		return n == 1
	}
	return false
}

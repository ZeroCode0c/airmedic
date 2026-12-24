// Package i18n translates the CLI. Catalogs are flat JSON files embedded in the
// binary (en is the base and the fallback); plural entries are {"one","other"}.
//
// Resolution: AIRMEDIC_LANG → language saved in $XDG_CONFIG_HOME/airmedic/config.json
// → LC_ALL / LC_MESSAGES / LANG → English.
package i18n

import (
	"bufio"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

//go:embed *.json
var catalogFS embed.FS

// Base is the base language and the fallback for missing keys.
const Base = "en"

type entry struct {
	text   string
	one    string
	other  string
	plural bool
}

func (e *entry) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &e.text)
	}
	var p struct{ One, Other string }
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	e.one, e.other, e.plural = p.One, p.Other, true
	return nil
}

var (
	mu       sync.RWMutex
	catalogs = map[string]map[string]entry{}
	active   = Base
)

func load(code string) map[string]entry {
	mu.RLock()
	c, ok := catalogs[code]
	mu.RUnlock()
	if ok {
		return c
	}
	c = map[string]entry{}
	if data, err := catalogFS.ReadFile(code + ".json"); err == nil {
		_ = json.Unmarshal(data, &c)
	}
	mu.Lock()
	catalogs[code] = c
	mu.Unlock()
	return c
}

var codeFile = regexp.MustCompile(`^[a-z]{2}\.json$`)

// Available lists the language codes, base first.
func Available() []string {
	entries, _ := catalogFS.ReadDir(".")
	var out []string
	for _, e := range entries {
		if codeFile.MatchString(e.Name()) {
			out = append(out, e.Name()[:2])
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i] == Base || out[j] == Base {
			return out[i] == Base
		}
		return out[i] < out[j]
	})
	if len(out) == 0 {
		return []string{Base}
	}
	return out
}

// Raw returns the embedded catalog file (for tests and tooling).
func Raw(code string) ([]byte, error) { return catalogFS.ReadFile(code + ".json") }

// LanguageName is the language's own name ("Español"), or the code.
func LanguageName(code string) string {
	if e, ok := load(code)["_meta.name"]; ok && !e.plural && e.text != "" {
		return e.text
	}
	return code
}

func isAvailable(code string) bool {
	for _, c := range Available() {
		if c == code {
			return true
		}
	}
	return false
}

// Match turns a locale tag into an available code: "es_AR.UTF-8", "es-MX", "ES" → "es";
// "C", "POSIX" and unknown languages → "".
func Match(tag string) string {
	tag = strings.ToLower(strings.TrimSpace(tag))
	code := strings.FieldsFunc(tag, func(r rune) bool { return r == '_' || r == '.' || r == '@' || r == '-' })
	if len(code) == 0 || code[0] == "c" || code[0] == "posix" {
		return ""
	}
	if isAvailable(code[0]) {
		return code[0]
	}
	return ""
}

// SetLanguage selects the active language (unknown → base).
func SetLanguage(code string) {
	if !isAvailable(code) {
		code = Base
	}
	mu.Lock()
	active = code
	mu.Unlock()
}

// Language is the active language code.
func Language() string {
	mu.RLock()
	defer mu.RUnlock()
	return active
}

// Has reports whether key exists in the active or the base catalog.
func Has(key string) bool {
	if _, ok := load(Language())[key]; ok {
		return true
	}
	_, ok := load(Base)[key]
	return ok
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

// T translates key. args are name/value pairs: T("list.count", "n", 3). Plural
// entries pick "one" when n == 1. Unknown placeholders are left as they are; a
// missing key returns the key itself.
func T(key string, args ...any) string {
	e, ok := load(Language())[key]
	if !ok {
		if e, ok = load(Base)[key]; !ok {
			return key
		}
	}
	vars := map[string]string{}
	for i := 0; i+1 < len(args); i += 2 {
		vars[fmt.Sprint(args[i])] = format(args[i+1])
	}
	text := e.text
	if e.plural {
		text = e.other
		if n, err := strconv.ParseFloat(vars["n"], 64); err == nil && n == 1 {
			text = e.one
		}
	}
	return placeholder.ReplaceAllStringFunc(text, func(m string) string {
		if v, ok := vars[m[1:len(m)-1]]; ok {
			return v
		}
		return m
	})
}

func format(v any) string {
	switch x := v.(type) {
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	case nil:
		return "—"
	}
	return fmt.Sprint(v)
}

// ── Persistence ────────────────────────────────────────────────────

// ConfigFile is $XDG_CONFIG_HOME/airmedic/config.json (default ~/.config).
func ConfigFile() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "airmedic", "config.json")
}

func readConfig() map[string]any {
	cfg := map[string]any{}
	if data, err := os.ReadFile(ConfigFile()); err == nil {
		_ = json.Unmarshal(data, &cfg)
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	return cfg
}

func writeConfig(cfg map[string]any) error {
	file := ConfigFile()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil && !isWindows() {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

func isWindows() bool { return os.PathSeparator == '\\' }

// SaveLanguage remembers code in the config file (0600, written atomically).
func SaveLanguage(code string) error {
	cfg := readConfig()
	cfg["lang"] = code
	return writeConfig(cfg)
}

// ResetLanguage forgets the saved language; the file goes away if nothing else is in it.
func ResetLanguage() error {
	cfg := readConfig()
	delete(cfg, "lang")
	if len(cfg) == 0 {
		err := os.Remove(ConfigFile())
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return writeConfig(cfg)
}

// Origin says where the resolved language came from.
type Origin string

const (
	FromEnv     Origin = "env"
	FromConfig  Origin = "config"
	FromSystem  Origin = "system"
	FromDefault Origin = "default"
)

// SystemLanguage is the first non-empty of LC_ALL, LC_MESSAGES, LANG, matched.
func SystemLanguage() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return Match(v)
		}
	}
	return ""
}

// Resolve picks the language: env > config > system > default.
func Resolve() (string, Origin) {
	if c := Match(os.Getenv("AIRMEDIC_LANG")); c != "" {
		return c, FromEnv
	}
	if s, ok := readConfig()["lang"].(string); ok {
		if c := Match(s); c != "" {
			return c, FromConfig
		}
	}
	if c := SystemLanguage(); c != "" {
		return c, FromSystem
	}
	return Base, FromDefault
}

// PickLanguage reads an answer to the prompt: a number, a code, a name, or Enter.
func PickLanguage(answer string, langs []string, suggested string) string {
	a := strings.ToLower(strings.TrimSpace(answer))
	if a == "" {
		return suggested
	}
	if n, err := strconv.Atoi(a); err == nil {
		if n >= 1 && n <= len(langs) {
			return langs[n-1]
		}
		return ""
	}
	for _, c := range langs {
		if c == a || strings.ToLower(LanguageName(c)) == a {
			return c
		}
	}
	return ""
}

// FirstRunPrompt asks for the language once, on the first interactive run. It
// never asks when interactive is false or a language was chosen (env or config).
// One buffered reader serves every attempt, so typed-ahead answers are not lost.
func FirstRunPrompt(in io.Reader, out io.Writer, interactive bool) {
	if _, origin := Resolve(); !interactive || origin == FromEnv || origin == FromConfig {
		return
	}
	langs := Available()
	suggested := SystemLanguage()
	if suggested == "" {
		suggested = Base
	}
	SetLanguage(suggested)
	fmt.Fprintln(out, T("lang.welcome"))
	for i, c := range langs {
		mark := ""
		if c == suggested {
			mark = "  ←"
		}
		fmt.Fprintf(out, "  %d) %s (%s)%s\n", i+1, LanguageName(c), c, mark)
	}
	r := bufio.NewReader(in)
	for attempt := 0; attempt < 3; attempt++ {
		fmt.Fprint(out, T("lang.choose", "max", len(langs), "def", LanguageName(suggested)))
		line, err := r.ReadString('\n')
		if err != nil && line == "" {
			break // EOF
		}
		if pick := PickLanguage(line, langs, suggested); pick != "" {
			SetLanguage(pick)
			if err := SaveLanguage(pick); err == nil {
				fmt.Fprintf(out, "%s\n\n", T("lang.saved", "name", LanguageName(pick), "file", ConfigFile()))
			}
			return
		}
		fmt.Fprintln(out, T("lang.invalid"))
	}
	SetLanguage(suggested) // use the suggestion without saving: ask again next time
}

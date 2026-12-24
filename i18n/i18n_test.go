package i18n

import (
	"encoding/json"
	"github.com/ZeroCode0c/airmedic/internal/diag"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

type rawEntry = any

func loadRaw(t *testing.T, path string) map[string]rawEntry {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]rawEntry{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return m
}

var varRe = regexp.MustCompile(`\{(\w+)\}`)

func varsOf(v rawEntry) (string, bool) {
	var texts []string
	plural := false
	switch x := v.(type) {
	case string:
		texts = []string{x}
	case map[string]any:
		plural = true
		for _, k := range []string{"one", "other"} {
			s, _ := x[k].(string)
			texts = append(texts, s)
		}
	}
	set := map[string]bool{}
	for _, s := range texts {
		for _, m := range varRe.FindAllStringSubmatch(s, -1) {
			set[m[1]] = true
		}
	}
	var out []string
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return strings.Join(out, ","), plural
}

func nonEmpty(v rawEntry) bool {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) != ""
	case map[string]any:
		one, _ := x["one"].(string)
		other, _ := x["other"].(string)
		return strings.TrimSpace(one) != "" && strings.TrimSpace(other) != "" && len(x) == 2
	}
	return false
}

func checkParity(t *testing.T, dir string) {
	en := loadRaw(t, filepath.Join(dir, "en.json"))
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, f := range files {
		if filepath.Base(f) == "en.json" {
			continue
		}
		cat := loadRaw(t, f)
		for k := range en {
			if _, ok := cat[k]; !ok {
				t.Errorf("%s: missing %s", f, k)
			}
		}
		for k, v := range cat {
			ev, ok := en[k]
			if !ok {
				t.Errorf("%s: extra key %s", f, k)
				continue
			}
			if !nonEmpty(v) {
				t.Errorf("%s: %s is empty or malformed", f, k)
			}
			a, ap := varsOf(v)
			b, bp := varsOf(ev)
			if a != b || ap != bp {
				t.Errorf("%s: %s has vars %q plural=%v, en has %q plural=%v", f, k, a, ap, b, bp)
			}
		}
	}
}

func TestCLICatalogParity(t *testing.T) { checkParity(t, ".") }

func TestWebCatalogParity(t *testing.T) {
	dir := filepath.Join("..", "web", "src", "lib", "i18n")
	if _, err := os.Stat(filepath.Join(dir, "en.json")); err != nil {
		t.Skip("web catalogs not present")
	}
	checkParity(t, dir)
}

// Every literal key used in Go code (T("…"), errors.New("a.b")) must exist.
func TestUsedKeysExist(t *testing.T) {
	en := loadRaw(t, "en.json")
	callRe := regexp.MustCompile(`\bT\(\s*"([^"]+)"`)
	keyArgRe := regexp.MustCompile(`\b(?:errors\.New|tr|tk|key)\(\s*"([a-z0-9_]+(?:\.[a-z0-9_]+)+)"`)
	var missing []string
	_ = filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", "web", ".git", "dist", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		src, _ := os.ReadFile(p)
		for _, re := range []*regexp.Regexp{callRe, keyArgRe} {
			for _, m := range re.FindAllStringSubmatch(string(src), -1) {
				k := m[1]
				if strings.HasPrefix(k, "alerts.") || strings.HasSuffix(k, ".") {
					continue // API error codes for the dashboard, or a prefix
				}
				if _, ok := en[k]; !ok {
					missing = append(missing, p+": "+k)
				}
			}
		}
		return nil
	})
	if len(missing) > 0 {
		t.Fatalf("keys used in code but missing from en.json:\n%s", strings.Join(missing, "\n"))
	}
}

// FindingCodes is every code the diagnosis can emit; each needs title, why and fix.
var findingCodes = []string{
	"no_gateway", "gateway_silent", "gateway_unreachable", "gateway_icmp_filtered",
	"internet_unreachable", "internet_icmp_filtered", "slow_wifi_link", "local_loss",
	"upstream_latency", "upstream_loss", "high_latency", "signal_unknown", "weak_signal",
	"low_snr", "busy_channel", "retries_distance", "retries_interference", "congested",
	"band_24", "speed_failed", "slow_download", "bufferbloat_down", "bufferbloat_up",
	"no_dns", "dns_failing", "dns_unreliable", "dns_slow", "internet_tcp_failed", "download_failed", "upload_failed",
}

func TestDynamicKeyFamilies(t *testing.T) {
	en := loadRaw(t, "en.json")
	need := []string{}
	for _, q := range []string{"excellent", "good", "fair", "weak", "very_weak", "unknown"} {
		need = append(need, "signal.q."+q)
	}
	for _, p := range []string{"latency", "download", "upload"} {
		need = append(need, "speed."+p)
	}
	for _, o := range []string{"env", "config", "system", "default"} {
		need = append(need, "lang.origin."+o)
	}
	for _, l := range []string{"low", "medium", "high"} {
		need = append(need, "doctor.cong."+l, "doctor.conf."+l)
	}
	for _, s := range []string{"critical", "warn", "info"} {
		need = append(need, "doctor.sev."+s)
	}
	for _, p := range []string{"wifi", "network", "radio", "dns", "latency", "download", "upload"} {
		need = append(need, "doctor.phase."+p)
	}
	for _, k := range []string{"measured", "estimated", "unavailable", "unsupported", "denied", "timeout", "failed", "skipped"} {
		need = append(need, "measure.kind."+k)
	}
	for _, c := range findingCodes {
		need = append(need, "doctor.f."+c, "doctor.f."+c+".why", "doctor.f."+c+".fix")
	}
	for _, m := range []string{"signal", "noise", "channel_busy", "retry_rate", "congestion", "gateway_latency",
		"internet_latency", "jitter", "download", "upload", "bufferbloat_down", "bufferbloat_up", "dns_best"} {
		need = append(need, "compare.metric."+m)
	}
	for _, c := range []string{"better", "worse", "same", "unknown"} {
		need = append(need, "compare.change."+c)
	}
	for _, w := range []string{"different_network", "different_bssid", "different_platform", "shallow_vs_deep", "method_changed"} {
		need = append(need, "compare.warn."+w)
	}
	for _, c := range []string{"signal", "noise", "channel_busy", "retry_rate", "neighbors", "gateway_icmp", "gateway_tcp",
		"internet_icmp", "internet_tcp", "dns_bench", "speed", "bufferbloat"} {
		need = append(need, "capabilities.name."+c)
	}
	for _, k := range need {
		if _, ok := en[k]; !ok {
			t.Errorf("missing %s", k)
		}
	}
}

// Codes emitted by the Go engine (add("code", …) / Code: "…") must have texts.
func TestEngineCodesHaveTexts(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("..", "internal", "diag", "*.go"))
	if len(files) == 0 {
		t.Skip("internal/diag not present")
	}
	en := loadRaw(t, "en.json")
	re := regexp.MustCompile(`\badd\(\s*"([a-z0-9_]+)"`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, _ := os.ReadFile(f)
		for _, m := range re.FindAllStringSubmatch(string(src), -1) {
			for _, suf := range []string{"", ".why", ".fix"} {
				if _, ok := en["doctor.f."+m[1]+suf]; !ok {
					t.Errorf("%s: no text for doctor.f.%s%s", f, m[1], suf)
				}
			}
		}
	}
}

func TestT(t *testing.T) {
	defer SetLanguage("en")
	SetLanguage("en")
	if got := T("list.count", "n", 1); got != "1 network" {
		t.Fatal(got)
	}
	if got := T("list.count", "n", 3); got != "3 networks" {
		t.Fatal(got)
	}
	SetLanguage("es")
	if got := T("list.count", "n", 1); got != "1 red" {
		t.Fatal(got)
	}
	if got := T("dns.setting", "servers", "1.1.1.1"); got != "Cambiando el DNS a 1.1.1.1…" {
		t.Fatal(got)
	}
	if !strings.Contains(T("dns.setting"), "{servers}") || T("no.such.key") != "no.such.key" {
		t.Fatal("placeholders and missing keys")
	}
	if T("doctor.latency_stats", "median", 3.5, "jitter", 0.0, "loss", 0) != "3.5 ms · jitter 0 ms · pérdida 0 %" {
		t.Fatal(T("doctor.latency_stats", "median", 3.5, "jitter", 0.0, "loss", 0))
	}
	SetLanguage("xx")
	if Language() != "en" {
		t.Fatal("unknown language must fall back to en")
	}
}

func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"AIRMEDIC_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		t.Setenv(k, "")
	}
	t.Cleanup(func() { SetLanguage("en") })
}

func TestMatch(t *testing.T) {
	for tag, want := range map[string]string{"es_AR.UTF-8": "es", "es-MX": "es", "ES": "es", "C": "", "POSIX": "", "xx_YY": "", "": "", "en_US@euro": "en"} {
		if got := Match(tag); got != want {
			t.Errorf("Match(%q) = %q, want %q", tag, got, want)
		}
	}
}

func TestResolutionOrder(t *testing.T) {
	isolate(t)
	expect := func(code string, origin Origin) {
		t.Helper()
		if c, o := Resolve(); c != code || o != origin {
			t.Fatalf("got %s/%s, want %s/%s", c, o, code, origin)
		}
	}
	expect("en", FromDefault)
	t.Setenv("LANG", "es_ES.UTF-8")
	expect("es", FromSystem)
	if err := SaveLanguage("en"); err != nil {
		t.Fatal(err)
	}
	expect("en", FromConfig)
	t.Setenv("AIRMEDIC_LANG", "es")
	expect("es", FromEnv)
	if err := ResetLanguage(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AIRMEDIC_LANG", "")
	expect("es", FromSystem)
	if _, err := os.Stat(ConfigFile()); !os.IsNotExist(err) {
		t.Fatal("reset must remove an otherwise empty config file")
	}
}

func TestFirstNonEmptyLocaleVar(t *testing.T) {
	isolate(t)
	t.Setenv("LC_MESSAGES", "es_ES")
	t.Setenv("LANG", "en_US")
	if c, _ := Resolve(); c != "es" {
		t.Fatal(c)
	}
}

func TestResetKeepsOtherSettings(t *testing.T) {
	isolate(t)
	os.MkdirAll(filepath.Dir(ConfigFile()), 0o700)
	os.WriteFile(ConfigFile(), []byte(`{"lang":"es","other":1}`), 0o600)
	if err := ResetLanguage(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(ConfigFile())
	if strings.Contains(string(data), "lang") || !strings.Contains(string(data), "other") {
		t.Fatalf("got %s", data)
	}
}

func TestConfigFileIsPrivateAndAtomic(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX permission bits")
	}
	isolate(t)
	if err := SaveLanguage("es"); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(ConfigFile())
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v err %v", st.Mode(), err)
	}
	dir, _ := os.Stat(filepath.Dir(ConfigFile()))
	if dir.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", dir.Mode())
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(ConfigFile()), "*.tmp"))
	if len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

func TestPickLanguage(t *testing.T) {
	langs := []string{"en", "es"}
	cases := map[string]string{"2": "es", "es": "es", "Español": "es", " ESPAÑOL \n": "es", "9": "", "0": "", "x": ""}
	for in, want := range cases {
		if got := PickLanguage(in, langs, "en"); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
	if PickLanguage("", langs, "es") != "es" {
		t.Fatal("Enter picks the suggestion")
	}
}

func TestFirstRunPromptSavesChoice(t *testing.T) {
	isolate(t)
	var out strings.Builder
	FirstRunPrompt(strings.NewReader("2\n"), &out, true)
	if c, o := Resolve(); c != "es" || o != FromConfig {
		t.Fatalf("got %s/%s", c, o)
	}
	if !strings.Contains(out.String(), "Español") {
		t.Fatal(out.String())
	}
}

// Several buffered lines must all be read: the TS version once lost them.
func TestFirstRunPromptBufferedAnswers(t *testing.T) {
	isolate(t)
	t.Setenv("LANG", "es_ES.UTF-8")
	var out strings.Builder
	FirstRunPrompt(strings.NewReader("x\ny\n1\n"), &out, true)
	if c, o := Resolve(); c != "en" || o != FromConfig {
		t.Fatalf("third answer lost: %s/%s\n%s", c, o, out.String())
	}
}

func TestFirstRunPromptThreeInvalidUsesSuggestion(t *testing.T) {
	isolate(t)
	t.Setenv("LANG", "es_ES.UTF-8")
	var out strings.Builder
	FirstRunPrompt(strings.NewReader("x\ny\nz\n"), &out, true)
	if _, o := Resolve(); o != FromSystem {
		t.Fatal("must not save")
	}
	if T("signal.signal") != "Señal" {
		t.Fatal("suggestion must be active")
	}
}

func TestFirstRunPromptEOFWithoutNewline(t *testing.T) {
	isolate(t)
	var out strings.Builder
	FirstRunPrompt(strings.NewReader("es"), &out, true)
	if c, _ := Resolve(); c != "es" {
		t.Fatal("last line without newline must count")
	}
}

func TestFirstRunPromptNeverAsksWithoutTTY(t *testing.T) {
	isolate(t)
	var out strings.Builder
	FirstRunPrompt(strings.NewReader("2\n"), &out, false)
	if out.Len() != 0 {
		t.Fatal("wrote without a TTY")
	}
}

func TestFirstRunPromptSkippedWhenChosen(t *testing.T) {
	isolate(t)
	t.Setenv("AIRMEDIC_LANG", "es")
	var out strings.Builder
	FirstRunPrompt(strings.NewReader("1\n"), &out, true)
	if out.Len() != 0 {
		t.Fatal("asked although AIRMEDIC_LANG is set")
	}
}

// Every code, metric and capability the diagnosis package exposes has texts in
// every catalog (en and es).
func TestDiagVocabularyHasTexts(t *testing.T) {
	for _, code := range Available() {
		cat := loadRaw(t, code+".json")
		var need []string
		for _, c := range diag.Codes {
			need = append(need, "doctor.f."+c, "doctor.f."+c+".why", "doctor.f."+c+".fix")
		}
		for _, m := range diag.MetricKeys() {
			need = append(need, "compare.metric."+m)
		}
		for _, c := range diag.CapabilityNames {
			need = append(need, "capabilities.name."+c)
		}
		for _, k := range need {
			if _, ok := cat[k]; !ok {
				t.Errorf("%s.json: missing %s", code, k)
			}
		}
	}
}

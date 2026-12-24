package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ZeroCode0c/airmedic/i18n"
	"github.com/ZeroCode0c/airmedic/internal/diag"
	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/monitor"
	"github.com/ZeroCode0c/airmedic/internal/report"
	"github.com/ZeroCode0c/airmedic/internal/speedtest"
	"github.com/ZeroCode0c/airmedic/internal/store"
	"github.com/ZeroCode0c/airmedic/internal/term"
	"github.com/ZeroCode0c/airmedic/internal/wifi"
)

type harness struct {
	app      *App
	out, err bytes.Buffer
	calls    map[string]int
}

func lat(median float64, n, lost int) measure.M[measure.Latency] {
	s := make([]float64, n)
	for i := range s {
		s[i] = median
	}
	return measure.Of(measure.Stats(s, lost), "icmp").Via("udp4 echo")
}

func healthyReport() report.Report {
	w := 0.4
	return report.Report{
		Schema: report.ReportSchema, Version: "test", CreatedAt: "2026-01-02T03:04:05Z", Platform: "linux",
		Wifi: report.Wifi{SSID: "DemoNet", Iface: "wlan0", Band: "5", Channel: 36, Security: "WPA2", BSSID: "02:00:00:00:00:01",
			SignalDBm: measure.Of(-55, "nl80211"), NoiseDBm: measure.NoneAs[int](measure.Unsupported, "no noise floor"),
			ChannelBusyPct: measure.NoneAs[float64](measure.Skipped, "not --deep"),
			RetryRatePct:   measure.NoneAs[float64](measure.Unsupported, "driver does not count retries")},
		Congestion: report.Congestion{Level: "low", Count: 1, Weighted: &w},
		Network: report.Network{LocalIP: "192.0.2.10", Gateway: "192.0.2.1",
			GatewayICMP: lat(3, 5, 0), GatewayTCP: lat(4, 5, 0), InternetICMP: lat(20, 5, 0), InternetTCP: lat(22, 5, 0),
			DNS: []report.DNSServer{{Address: "1.1.1.1", Provider: "Cloudflare"}}},
		Findings: []report.Finding{},
	}
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AIRMEDIC_HOME", t.TempDir())
	for _, k := range []string{"AIRMEDIC_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		t.Setenv(k, "")
	}
	t.Cleanup(func() { i18n.SetLanguage("en") })
	h := &harness{calls: map[string]int{}}
	call := func(n string) { h.calls[n]++ }
	h.app = &App{
		Out: &h.out, Err: &h.err, In: strings.NewReader(""), Version: "test",
		D: Deps{
			WifiCurrent: func(context.Context) (wifi.Info, error) {
				call("current")
				return wifi.Info{SSID: "DemoNet", Security: "WPA2", Channel: 36, Band: "5",
					Signal: measure.Est(-62, "nmcli", "NetworkManager % mapped to dBm")}, nil
			},
			WifiPassword: func(_ context.Context, n string) (string, error) { call("password"); return "s3cret-pass", nil },
			WifiSecurity: func(context.Context, string) string { call("security"); return "WPA2" },
			WifiSaved: func(context.Context) ([]wifi.Saved, error) {
				return []wifi.Saved{{Name: "A"}, {Name: "B"}}, nil
			},
			Copy: func(context.Context, string) error { call("copy"); return nil },
			Speed: func(_ context.Context, on func(speedtest.Phase)) (report.Speed, error) {
				on("download")
				return report.Speed{Download: 120, Upload: 30, IdleLatency: lat(15, 6, 0)}, nil
			},
			DNSServers:  func(context.Context) []string { return []string{"1.1.1.1"} },
			DNSValidate: func(p, s string) ([]string, error) { return nil, errors.New("dns.err.invalid") },
			DNSSet:      func(_ context.Context, s []string) error { call("set:" + strings.Join(s, ",")); return nil },
			DNSReset:    func(context.Context) error { call("reset"); return nil },
			DNSDescribe: func(s string) string { return "Cloudflare" },
			Collect: func(_ context.Context, o DoctorOptions) (report.Report, error) {
				call("collect")
				if o.OnPhase != nil {
					o.OnPhase("network")
					o.OnPhase("no-such-phase")
				}
				r := healthyReport()
				r.Deep = o.Deep
				r.Findings = diag.Diagnose(r)
				return r, nil
			},
			Monitor:  func(context.Context, *App, MonitorOptions) error { call("monitor"); return nil },
			Watch:    func(context.Context, *App, time.Duration) error { call("watch"); return nil },
			ReadFile: os.ReadFile,
			Now:      time.Now,
		},
	}
	return h
}

func (h *harness) run(args ...string) int {
	h.out.Reset()
	h.err.Reset()
	return Execute(h.app, args)
}

var braces = regexp.MustCompile(`\{\w+\}`)

func noPlaceholders(t *testing.T, s string) {
	t.Helper()
	if braces.MatchString(s) {
		t.Fatalf("untranslated placeholder in:\n%s", s)
	}
}

func TestUsageErrorsExit2(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{{"nope"}, {"monitor", "-p", "0"}, {"ui", "-i", "5s"}, {"watch", "-i", "0"},
		{"dns", "set"}, {"doctor", "--bogus"}, {"lang", "xx"}, {"explain", "nope"}, {"analyze"}} {
		if code := h.run(append(args, "--no-lang-prompt")...); code != 2 {
			t.Errorf("%v: exit %d, stderr %q", args, code, h.err.String())
		}
	}
	if h.calls["monitor"]+h.calls["watch"] != 0 {
		t.Fatal("invalid flags must not start anything")
	}
}

func TestNoLangPromptAnywhereAndFlagsPassThrough(t *testing.T) {
	h := newHarness(t)
	if code := h.run("monitor", "--no-lang-prompt", "-p", "8080", "--no-open"); code != 0 || h.calls["monitor"] != 1 {
		t.Fatalf("exit %d %s", code, h.err.String())
	}
	var got MonitorOptions
	h.app.D.Monitor = func(_ context.Context, _ *App, o MonitorOptions) error { got = o; return nil }
	h.run("ui", "--host", "::1", "-i", "7")
	if got.Port != 3142 || got.Host != "::1" || got.Interval != 7*time.Second || !got.Open || got.PingHost != "1.1.1.1" {
		t.Fatalf("%+v", got)
	}
}

func TestFirstRunPromptOnlyWhenInteractive(t *testing.T) {
	h := newHarness(t)
	h.app.Interactive = true
	h.app.In = strings.NewReader("2\n")
	h.run("list")
	if c, o := i18n.Resolve(); c != "es" || o != i18n.FromConfig {
		t.Fatalf("prompt did not run: %s/%s", c, o)
	}
	if !strings.Contains(h.out.String(), "Redes Wi-Fi guardadas") {
		t.Fatalf("output not in Spanish: %s", h.out.String())
	}
	h2 := newHarness(t)
	h2.app.Interactive = true
	h2.app.In = strings.NewReader("2\n")
	h2.run("doctor", "--json")
	if _, o := i18n.Resolve(); o == i18n.FromConfig {
		t.Fatal("--json must never prompt")
	}
}

func TestPass(t *testing.T) {
	h := newHarness(t)
	if code := h.run("pass", "-c"); code != 0 {
		t.Fatal(h.err.String())
	}
	if !strings.Contains(h.out.String(), "s3cret-pass") || h.calls["copy"] != 1 {
		t.Fatal(h.out.String())
	}
	h.app.D.WifiCurrent = func(context.Context) (wifi.Info, error) { return wifi.Info{}, nil }
	if code := h.run("pass"); code != 1 || !strings.Contains(h.err.String(), "Not connected") {
		t.Fatalf("%d %s", code, h.err.String())
	}
	h.app.D.WifiPassword = func(context.Context, string) (string, error) { return "", errors.New("pass.err.denied") }
	if code := h.run("pass", "Other"); code != 1 || !strings.Contains(h.err.String(), "Permission denied") {
		t.Fatalf("error key not translated: %s", h.err.String())
	}
	h.app.D.WifiPassword = func(context.Context, string) (string, error) { return "pw", nil }
	h.app.D.Copy = func(context.Context, string) error { return term.ErrNoClipboard }
	h.run("pass", "X", "--copy")
	if !strings.Contains(h.out.String(), "Could not copy") {
		t.Fatal(h.out.String())
	}
}

func TestQR(t *testing.T) {
	h := newHarness(t)
	if code := h.run("qr"); code != 0 || !strings.Contains(h.out.String(), "█") {
		t.Fatalf("%d %s", code, h.err.String())
	}
	// A protected network whose password cannot be read must not become an open-network QR.
	h.app.D.WifiPassword = func(context.Context, string) (string, error) { return "", nil }
	if code := h.run("qr", "Saved"); code != 1 {
		t.Fatal("protected network without password must fail")
	}
	h.app.D.WifiSecurity = func(context.Context, string) string { return "Open" }
	if code := h.run("qr", "Cafe"); code != 0 {
		t.Fatal("open network needs no password")
	}
}

func TestListPluralAndEmpty(t *testing.T) {
	h := newHarness(t)
	h.run("list")
	if !strings.Contains(h.out.String(), "(2 networks)") || !strings.Contains(h.out.String(), "2. B") {
		t.Fatal(h.out.String())
	}
	h.app.D.WifiSaved = func(context.Context) ([]wifi.Saved, error) { return nil, nil }
	if code := h.run("list"); code != 0 || !strings.Contains(h.err.String(), "No saved") {
		t.Fatal(h.err.String())
	}
}

func TestSignalShowsEstimate(t *testing.T) {
	h := newHarness(t)
	h.run("signal")
	out := h.out.String()
	if !strings.Contains(out, "≈ -62 dBm") || !strings.Contains(out, "NetworkManager % mapped to dBm") {
		t.Fatal(out)
	}
	h.app.D.WifiCurrent = func(context.Context) (wifi.Info, error) {
		return wifi.Info{SSID: "X", Signal: measure.NoneAs[int](measure.Denied, "polkit")}, nil
	}
	h.run("signal")
	if !strings.Contains(h.out.String(), "permission denied (polkit)") {
		t.Fatal(h.out.String())
	}
}

func TestDNS(t *testing.T) {
	h := newHarness(t)
	if code := h.run("dns", "set", "nope"); code != 2 || !strings.Contains(h.err.String(), "not a valid") {
		t.Fatalf("%d %s", code, h.err.String())
	}
	h.run("dns", "fix")
	if h.calls["set:1.1.1.1,1.0.0.1"] != 1 {
		t.Fatal(h.calls)
	}
	h.run("dns")
	if !strings.Contains(h.out.String(), "1.1.1.1 (Cloudflare)") {
		t.Fatal(h.out.String())
	}
	h.app.D.DNSReset = func(context.Context) error { return errors.New("dns.err.denied") }
	if code := h.run("dns", "reset"); code != 1 || !strings.Contains(h.err.String(), "NetworkManager refused") {
		t.Fatal(h.err.String())
	}
}

func TestDoctorNeverReadsPassword(t *testing.T) {
	h := newHarness(t)
	if code := h.run("doctor", "--no-speed"); code != 0 {
		t.Fatal(h.err.String())
	}
	if h.calls["password"] != 0 {
		t.Fatal("doctor read the Wi-Fi password")
	}
	out := h.out.String()
	for _, want := range []string{"DemoNet", "Router (ping)", "3 ms · jitter 0 ms · loss 0 %", "not supported (no noise floor)", "No issues detected"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Channel busy") {
		t.Error("skipped measurements must be hidden")
	}
}

func TestRenderFindingsInterpolatesEvidence(t *testing.T) {
	var b bytes.Buffer
	renderFindings(&b, term.Style{}, []report.Finding{
		{Code: "bufferbloat_down", Severity: report.Critical, Confidence: report.High,
			Evidence: map[string]any{"idleMs": 15.0, "loadedMs": 180.25, "addedMs": 165.0}},
		{Code: "gateway_icmp_filtered", Severity: report.Info, Confidence: report.High, Evidence: map[string]any{"gateway": "192.0.2.1"}},
		{Code: "future_code", Severity: report.Warn, Confidence: report.Low},
	})
	out := b.String()
	noPlaceholders(t, out)
	for _, want := range []string{"Critical", "+165 ms", "15 ms idle to 180.3 ms", "→ Enable SQM", "confidence: high",
		"evidence: addedMs=165, idleMs=15, loadedMs=180.3", "future_code", "—"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Index(out, "Critical") > strings.Index(out, "Warnings") || strings.Index(out, "Warnings") > strings.Index(out, "Notes") {
		t.Error("severity order")
	}
}

// Every finding code renders in both languages with no raw placeholder, given
// the evidence the engine actually attaches (here: any evidence at all).
func TestEveryFindingRendersInEveryLanguage(t *testing.T) {
	defer i18n.SetLanguage("en")
	for _, lang := range i18n.Available() {
		i18n.SetLanguage(lang)
		for _, c := range diag.Codes {
			var b bytes.Buffer
			renderFinding(&b, term.Style{}, report.Finding{Code: c, Severity: report.Warn, Confidence: report.Medium})
			noPlaceholders(t, b.String())
			if strings.Contains(b.String(), "doctor.f.") {
				t.Errorf("%s/%s: missing text", lang, c)
			}
		}
	}
}

func TestDoctorJSONAndCompare(t *testing.T) {
	h := newHarness(t)
	if code := h.run("doctor", "--json", "--no-speed"); code != 0 {
		t.Fatal(h.err.String())
	}
	if h.err.Len() != 0 {
		t.Fatalf("--json must keep stderr quiet, got %q", h.err.String())
	}
	file := filepath.Join(t.TempDir(), "before.json")
	os.WriteFile(file, h.out.Bytes(), 0o600)
	if _, err := diag.ParseReport(h.out.Bytes()); err != nil {
		t.Fatalf("doctor --json is not a valid report: %v", err)
	}

	h.run("doctor", "--no-speed", "--compare", file)
	out := h.out.String()
	if !strings.Contains(out, "Compared with before.json") || !strings.Contains(out, "Router latency") {
		t.Fatal(out)
	}
	noPlaceholders(t, out)

	h.run("doctor", "--json", "--compare", file)
	var wrap map[string]json.RawMessage
	if json.Unmarshal(h.out.Bytes(), &wrap) != nil || wrap["report"] == nil || wrap["comparison"] == nil {
		t.Fatalf("wrapper: %s", h.out.String())
	}
}

func TestDoctorCompareBadFileFailsBeforeMeasuring(t *testing.T) {
	h := newHarness(t)
	bad := filepath.Join(t.TempDir(), "x.json")
	os.WriteFile(bad, []byte(`{"schema": 99}`), 0o600)
	for _, f := range []string{bad, filepath.Join(t.TempDir(), "missing.json")} {
		if code := h.run("doctor", "--compare", f); code != 2 {
			t.Fatalf("exit %d", code)
		}
	}
	if h.calls["collect"] != 0 {
		t.Fatal("measured before validating --compare")
	}
	if !strings.Contains(h.err.String(), "Could not read") {
		t.Fatal(h.err.String())
	}
}

func TestCompareCommandMarksMethodChange(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	a, b := healthyReport(), healthyReport()
	b.Network.GatewayICMP = measure.Of(measure.Stats([]float64{30, 30, 30}, 0), "ping").Via("ping binary")
	b.Wifi.SignalDBm = measure.Est(-70, "nmcli", "percent")
	for name, r := range map[string]report.Report{"a.json": a, "b.json": b} {
		data, _ := json.Marshal(r)
		os.WriteFile(filepath.Join(dir, name), data, 0o600)
	}
	if code := h.run("compare", filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json")); code != 0 {
		t.Fatal(h.err.String())
	}
	out := h.out.String()
	for _, want := range []string{"≠", "≈", "obtained differently", "worse"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	noPlaceholders(t, out)
	h.run("compare", filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json"), "--json")
	var c diag.Comparison
	if err := json.Unmarshal(h.out.Bytes(), &c); err != nil || len(c.Metrics) == 0 {
		t.Fatalf("%v %s", err, h.out.String())
	}
}

func TestAnalyzeShowsStoredVsRecomputed(t *testing.T) {
	h := newHarness(t)
	r := healthyReport()
	r.Findings = []report.Finding{{Code: "weak_signal", Severity: report.Warn, Confidence: report.High}}
	data, _ := json.Marshal(r)
	file := filepath.Join(t.TempDir(), "r.json")
	os.WriteFile(file, data, 0o600)
	h.run("analyze", file)
	out := h.out.String()
	if !strings.Contains(out, "differs") || !strings.Contains(out, "weak_signal") {
		t.Fatal(out)
	}
	h.run("analyze", file, "--json")
	var res struct {
		Changed bool             `json:"changed"`
		Stored  []report.Finding `json:"storedFindings"`
	}
	if json.Unmarshal(h.out.Bytes(), &res) != nil || !res.Changed || len(res.Stored) != 1 {
		t.Fatal(h.out.String())
	}
	r.Findings = diag.Diagnose(r)
	data, _ = json.Marshal(r)
	os.WriteFile(file, data, 0o600)
	h.run("analyze", file)
	if !strings.Contains(h.out.String(), "match") {
		t.Fatal(h.out.String())
	}
}

func TestExplain(t *testing.T) {
	h := newHarness(t)
	h.run("explain")
	for _, c := range diag.Codes {
		if !strings.Contains(h.out.String(), c) {
			t.Errorf("explain does not list %s", c)
		}
	}
	h.run("explain", "dns_slow")
	if !strings.Contains(h.out.String(), "What to do") || braces.MatchString(h.out.String()) {
		t.Fatal(h.out.String())
	}
}

func TestCapabilities(t *testing.T) {
	h := newHarness(t)
	if code := h.run("capabilities"); code != 0 {
		t.Fatal(h.err.String())
	}
	out := h.out.String()
	if !strings.Contains(out, "not supported") || !strings.Contains(out, "icmp · udp4 echo") || !strings.Contains(out, "skipped") {
		t.Fatal(out)
	}
	h.run("capabilities", "--json")
	var res struct {
		Capabilities []diag.Capability `json:"capabilities"`
	}
	if json.Unmarshal(h.out.Bytes(), &res) != nil || len(res.Capabilities) != len(diag.CapabilityNames) {
		t.Fatal(h.out.String())
	}
}

func TestSpanishRowsAligned(t *testing.T) {
	h := newHarness(t)
	t.Setenv("AIRMEDIC_LANG", "es")
	h.run("doctor", "--no-speed")
	out := h.out.String()
	noPlaceholders(t, out)
	if !strings.Contains(out, "Conexión") || !strings.Contains(out, "Puerta de enlace") {
		t.Fatalf("not Spanish:\n%s", out)
	}
	row := regexp.MustCompile(`^  (Red|Seguridad|Puerta de enlace|IP local|Router \(ping\))( +)\S`)
	col, seen := -1, 0
	for _, line := range strings.Split(out, "\n") {
		m := row.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		seen++
		c := len([]rune(m[1])) + len(m[2])
		if col >= 0 && c != col {
			t.Fatalf("values not aligned (%d vs %d):\n%s", c, col, out)
		}
		col = c
	}
	if seen < 4 {
		t.Fatalf("only %d rows found:\n%s", seen, out)
	}
}

func TestLangCommand(t *testing.T) {
	h := newHarness(t)
	h.run("lang", "es")
	if c, o := i18n.Resolve(); c != "es" || o != i18n.FromConfig {
		t.Fatal(c, o)
	}
	h.run("lang")
	if !strings.Contains(h.out.String(), "Español (es)") {
		t.Fatal(h.out.String())
	}
	t.Setenv("AIRMEDIC_LANG", "en")
	h.run("lang", "--reset")
	if !strings.Contains(h.out.String(), "AIRMEDIC_LANG=en") {
		t.Fatal(h.out.String())
	}
}

func TestSpeed(t *testing.T) {
	h := newHarness(t)
	if code := h.run("speed"); code != 0 || !strings.Contains(h.out.String(), "120 Mbps") {
		t.Fatal(h.out.String(), h.err.String())
	}
	h.app.D.Speed = func(context.Context, func(speedtest.Phase)) (report.Speed, error) {
		return report.Speed{}, speedtest.ErrUnreachable
	}
	if code := h.run("speed"); code != 1 || !strings.Contains(h.err.String(), "speed.cloudflare.com") {
		t.Fatal(h.err.String())
	}
}

func TestWatchRender(t *testing.T) {
	st := watchState{Interval: 2, Time: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}
	st.add(monitor.Point{BW: store.BandwidthPoint{DownloadMbps: 12, UploadMbps: 3}, Lat: store.LatencyPoint{Ms: -1}}, monitor.Totals{Rx: 2048})
	st.add(monitor.Point{BW: store.BandwidthPoint{DownloadMbps: 4}, Lat: store.LatencyPoint{Ms: 20}}, monitor.Totals{Rx: 4096})
	lines := strings.Join(renderWatch(term.Style{}, st), "\n")
	noPlaceholders(t, lines)
	if !strings.Contains(lines, "peak 12 Mbps") || !strings.Contains(lines, "20 ms") || len(st.Lat) != 1 {
		t.Fatal(lines)
	}
	if got := sparkline(term.Style{}, []float64{0, 7, 14}, 30); got != "▁▄█" {
		t.Fatal(got)
	}
	if got := sparkline(term.Style{}, make([]float64, 50), 30); len([]rune(got)) != 30 {
		t.Fatal("width")
	}
}

func TestHelpers(t *testing.T) {
	if _, err := parsePositiveInt("1e3", 1, 5000); err == nil {
		t.Fatal("1e3 accepted")
	}
	if n, err := parsePositiveInt("3600", 1, 3600); err != nil || n != 3600 {
		t.Fatal(n, err)
	}
	link, base := dashboardURLs("0.0.0.0", 3142, "tok")
	if link != "http://127.0.0.1:3142/auth?token=tok" || base != "http://127.0.0.1:3142" {
		t.Fatal(link, base)
	}
	if _, base := dashboardURLs("::1", 80, "t"); base != "http://[::1]:80" {
		t.Fatal(base)
	}
	if maskPassword("ñandú-123") != "ña*****23" || maskPassword("abc") != "****" {
		t.Fatal(maskPassword("ñandú-123"))
	}
	if num(3.04) != "3" || num(180.25) != "180.3" {
		t.Fatal(num(3.04), num(180.25))
	}
}

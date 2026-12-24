package diag

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/report"
	"pgregory.net/rapid"
)

func metric(c Comparison, key string) MetricDelta {
	for _, m := range c.Metrics {
		if m.Key == key {
			return m
		}
	}
	panic("no metric " + key)
}

func TestCompareMetrics(t *testing.T) {
	cases := []struct {
		name   string
		key    string
		before func(*report.Report)
		after  func(*report.Report)
		change string
	}{
		{"signal up is better", "signal", nil, func(r *report.Report) { r.Wifi.SignalDBm = measure.Of(-50, "nl80211") }, "better"},
		{"signal down is worse", "signal", nil, func(r *report.Report) { r.Wifi.SignalDBm = measure.Of(-65, "nl80211") }, "worse"},
		{"signal within 2 dB is same", "signal", nil, func(r *report.Report) { r.Wifi.SignalDBm = measure.Of(-54, "nl80211") }, "same"},
		{"signal exactly threshold counts", "signal", nil, func(r *report.Report) { r.Wifi.SignalDBm = measure.Of(-53, "nl80211") }, "better"},
		{"signal unavailable is unknown", "signal", nil, func(r *report.Report) { r.Wifi.SignalDBm = measure.None[int]("x") }, "unknown"},
		{"noise down is better", "noise", nil, func(r *report.Report) { r.Wifi.NoiseDBm = measure.Of(-100, "nl80211") }, "better"},
		{"noise up is worse", "noise", nil, func(r *report.Report) { r.Wifi.NoiseDBm = measure.Of(-85, "nl80211") }, "worse"},
		{"busy up is worse", "channel_busy", nil, func(r *report.Report) { r.Wifi.ChannelBusyPct = measure.Of(40.0, "nl80211") }, "worse"},
		{"busy small change same", "channel_busy", nil, func(r *report.Report) { r.Wifi.ChannelBusyPct = measure.Of(23.0, "nl80211") }, "same"},
		{"retries down is better", "retry_rate", nil, func(r *report.Report) { r.Wifi.RetryRatePct = measure.Of(0.5, "nl80211") }, "better"},
		{"congestion up is worse", "congestion", nil, func(r *report.Report) { r.Congestion.Weighted = f64(2) }, "worse"},
		{"congestion nil is unknown", "congestion", nil, func(r *report.Report) { r.Congestion.Weighted = nil }, "unknown"},
		{"gateway latency up is worse", "gateway_latency", nil, func(r *report.Report) { r.Network.GatewayICMP = ok(10) }, "worse"},
		{"gateway falls back to TCP", "gateway_latency", func(r *report.Report) {
			r.Network.GatewayICMP = none()
		}, func(r *report.Report) { r.Network.GatewayICMP = none(); r.Network.GatewayTCP = ok(30) }, "worse"},
		{"gateway -1 median is unknown", "gateway_latency", nil, func(r *report.Report) {
			r.Network.GatewayICMP = measure.Of(measure.Stats(nil, 5), "test")
			r.Network.GatewayTCP = none()
		}, "unknown"},
		{"internet latency down is better", "internet_latency", nil, func(r *report.Report) { r.Network.InternetICMP = ok(10) }, "better"},
		{"jitter up is worse", "jitter", nil, func(r *report.Report) {
			r.Network.InternetICMP = measure.Of(measure.Stats([]float64{10, 30, 10, 30}, 0), "test")
		}, "worse"},
		{"download +5% is same", "download", nil, func(r *report.Report) { r.Speed.Download = 210 }, "same"},
		{"download +10% is better", "download", nil, func(r *report.Report) { r.Speed.Download = 220 }, "better"},
		{"download -30% is worse", "download", nil, func(r *report.Report) { r.Speed.Download = 140 }, "worse"},
		{"download 0 (failed) is unknown", "download", nil, func(r *report.Report) { r.Speed.Download = 0 }, "unknown"},
		{"no speed test is unknown", "upload", nil, func(r *report.Report) { r.Speed = nil }, "unknown"},
		{"upload small relative on small base", "upload", func(r *report.Report) { r.Speed.Upload = 2 },
			func(r *report.Report) { r.Speed.Upload = 2.3 }, "better"},
		{"bufferbloat down grows", "bufferbloat_down", nil, func(r *report.Report) { r.Speed.DownloadLatency = ok(80) }, "worse"},
		{"bufferbloat up shrinks", "bufferbloat_up", func(r *report.Report) { r.Speed.UploadLatency = ok(90) }, nil, "better"},
		{"bufferbloat without idle unknown", "bufferbloat_up", nil, func(r *report.Report) { r.Speed.IdleLatency = none() }, "unknown"},
		{"dns best improves", "dns_best", func(r *report.Report) {
			r.DNSBench = []report.DNSBench{{Server: "system", Stats: latN(40, 5, 0)}, {Server: "1.1.1.1", Stats: latN(30, 5, 0)}}
		}, func(r *report.Report) {
			r.DNSBench = []report.DNSBench{{Server: "system", Stats: latN(12, 5, 0)}, {Server: "1.1.1.1", Stats: measure.Stats(nil, 5)}}
		}, "better"},
		{"dns without bench unknown", "dns_best", nil, nil, "unknown"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, b := healthy(), healthy()
			if c.before != nil {
				c.before(&a)
			}
			if c.after != nil {
				c.after(&b)
			}
			m := metric(Compare(a, b), c.key)
			if m.Change != c.change {
				t.Fatalf("%s: change %s, want %s (%+v)", c.key, m.Change, c.change, m)
			}
			if c.change == "unknown" && m.Delta != nil {
				t.Errorf("unknown change with a delta")
			}
			if c.change != "unknown" && (m.Delta == nil || m.Before == nil || m.After == nil) {
				t.Errorf("known change without values")
			}
		})
	}
}

func TestCompareEstimatedAndOrigin(t *testing.T) {
	a, b := healthy(), healthy()
	b.Wifi.SignalDBm = measure.Est(-50, "nmcli", "percent")
	c := Compare(a, b)
	m := metric(c, "signal")
	if !m.Estimated {
		t.Error("estimated not flagged")
	}
	if m.Comparable || !slices.Contains(c.Warnings, "method_changed:signal") {
		t.Errorf("source change not flagged: %+v %v", m, c.Warnings)
	}
	if m.Change != "better" {
		t.Errorf("change still computed, got %s", m.Change)
	}

	a, b = healthy(), healthy()
	a.Network.GatewayICMP = a.Network.GatewayICMP.Via("udp4 echo")
	b.Network.GatewayICMP = b.Network.GatewayICMP.Via("ping binary")
	c = Compare(a, b)
	if metric(c, "gateway_latency").Comparable || !slices.Contains(c.Warnings, "method_changed:gateway_latency") {
		t.Errorf("method change not flagged: %v", c.Warnings)
	}

	// ICMP before, TCP fallback after: different origins.
	a, b = healthy(), healthy()
	b.Network.GatewayICMP = none()
	b.Network.GatewayTCP = measure.Of(latN(3, 5, 0), "tcp")
	if metric(Compare(a, b), "gateway_latency").Comparable {
		t.Error("ICMP vs TCP fallback marked comparable")
	}

	// Unknown side: nothing to compare, no warning.
	a, b = healthy(), healthy()
	b.Wifi.SignalDBm = measure.None[int]("x")
	c = Compare(a, b)
	if !metric(c, "signal").Comparable || slices.Contains(c.Warnings, "method_changed:signal") {
		t.Error("unknown side should not warn")
	}
}

func TestCompareWarnings(t *testing.T) {
	a, b := healthy(), healthy()
	if w := Compare(a, b).Warnings; len(w) != 0 {
		t.Fatalf("identical reports warn: %v", w)
	}
	b.Wifi.SSID = "Cafe"
	b.Wifi.BSSID = "11:11:11:11:11:11"
	b.Platform = "darwin"
	b.Deep = true
	w := Compare(a, b).Warnings
	want := []string{"different_network", "different_platform", "shallow_vs_deep"}
	if !reflect.DeepEqual(w, want) {
		t.Fatalf("warnings %v, want %v", w, want)
	}
	b = healthy()
	b.Wifi.BSSID = "11:11:11:11:11:11"
	if w := Compare(a, b).Warnings; !reflect.DeepEqual(w, []string{"different_bssid"}) {
		t.Fatalf("got %v", w)
	}
	b.Wifi.BSSID = strings.ToUpper(a.Wifi.BSSID)
	if w := Compare(a, b).Warnings; len(w) != 0 {
		t.Fatalf("BSSID case should not matter: %v", w)
	}
	b.Wifi.BSSID = ""
	if w := Compare(a, b).Warnings; len(w) != 0 {
		t.Fatalf("missing BSSID should not warn: %v", w)
	}
}

func TestCompareFindings(t *testing.T) {
	a, b := healthy(), healthy()
	a.Findings = []report.Finding{{Code: "weak_signal", Severity: report.Warn}, {Code: "band_24"}, {Code: "band_24"}, {Code: ""}}
	b.Findings = []report.Finding{{Code: "weak_signal", Severity: report.Critical}, {Code: "dns_slow"}}
	c := Compare(a, b)
	if got := codes(c.New); !reflect.DeepEqual(got, []string{"dns_slow"}) {
		t.Errorf("new %v", got)
	}
	if got := codes(c.Resolved); !reflect.DeepEqual(got, []string{"band_24"}) {
		t.Errorf("resolved %v", got)
	}
	if len(c.Persisting) != 1 || c.Persisting[0][0].Severity != report.Warn || c.Persisting[0][1].Severity != report.Critical {
		t.Errorf("persisting %+v", c.Persisting)
	}
}

func TestMetricKeys(t *testing.T) {
	want := []string{"signal", "noise", "channel_busy", "retry_rate", "congestion", "gateway_latency",
		"internet_latency", "jitter", "download", "upload", "bufferbloat_down", "bufferbloat_up", "dns_best"}
	if !reflect.DeepEqual(MetricKeys(), want) {
		t.Fatal(MetricKeys())
	}
}

func TestParseReport(t *testing.T) {
	r := healthy()
	r.Wifi.SignalDBm = measure.Of(0, "x") // a zero value must survive
	r.Congestion.Weighted = f64(0)
	r.Findings = Diagnose(r)
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"signalDbm":{"kind":"measured","value":0`) {
		t.Fatalf("zero value dropped: %s", data)
	}
	got, err := ParseReport(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(normalize(t, got), normalize(t, r)) {
		t.Fatalf("round trip differs")
	}
	if v, okv := got.Wifi.SignalDBm.Get(); !okv || v != 0 {
		t.Fatalf("signal %+v", got.Wifi.SignalDBm)
	}

	// The wrapper written by `doctor --compare --json`.
	wrapped, _ := json.Marshal(map[string]any{"report": r, "comparison": Compare(r, r)})
	if _, err := ParseReport(wrapped); err != nil {
		t.Fatalf("wrapped: %v", err)
	}

	for _, c := range []struct {
		in   string
		want error
	}{
		{"", ErrInvalid}, {"not json", ErrInvalid}, {"[]", ErrInvalid}, {"null", ErrInvalid}, {`"x"`, ErrInvalid},
		{`{}`, ErrSchema}, {`{"schema":2}`, ErrSchema}, {`{"schema":"1"}`, ErrSchema}, {`{"schema":0}`, ErrSchema},
		{`{"schema":1,"wifi":{"ssid":5}}`, ErrInvalid},
		{`{"schema":1}`, nil},
		{`{"schema":1,"wifi":{"signalDbm":{"kind":"from-the-future","value":3}}}`, nil},
	} {
		_, err := ParseReport([]byte(c.in))
		if !errors.Is(err, c.want) {
			t.Errorf("ParseReport(%q) = %v, want %v", c.in, err, c.want)
		}
	}
	// A minimal report compares without panicking; everything unknown.
	min, _ := ParseReport([]byte(`{"schema":1}`))
	for _, m := range Compare(min, r).Metrics {
		if m.Change != "unknown" {
			t.Errorf("%s: %s from an empty report", m.Key, m.Change)
		}
	}
}

// normalize compares through JSON (nil vs empty slices, map[string]any numbers).
func normalize(t interface{ Fatal(...any) }, r report.Report) any {
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	_ = json.Unmarshal(data, &v)
	return v
}

func TestDiagnoseSurvivesSaving(t *testing.T) {
	// Diagnose is pure: a saved report re-analyses to the same findings.
	rapid.Check(t, func(t *rapid.T) {
		r := genReport(t)
		before := Diagnose(r)
		r.Findings = before
		data, err := json.Marshal(r)
		if err != nil {
			t.Skip("report not serialisable (NaN in a measurement)")
		}
		loaded, err := ParseReport(data)
		if err != nil {
			t.Fatalf("ParseReport: %v", err)
		}
		after := Diagnose(loaded)
		fb, _ := json.Marshal(before)
		fa, _ := json.Marshal(after)
		if string(fa) != string(fb) {
			t.Fatalf("findings changed after saving:\n%s\n%s", fb, fa)
		}
	})
}

func TestFindingsAlwaysSerialise(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		if _, err := json.Marshal(Diagnose(genReport(t))); err != nil {
			t.Fatal(err)
		}
	})
}

func TestCompareSelfProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		r := genReport(t)
		c := Compare(r, r)
		for _, m := range c.Metrics {
			if m.Change != "same" && m.Change != "unknown" {
				t.Fatalf("%s: %s comparing a report with itself", m.Key, m.Change)
			}
			if !m.Comparable {
				t.Fatalf("%s not comparable with itself", m.Key)
			}
		}
		if len(c.New) != 0 || len(c.Resolved) != 0 || len(c.Warnings) != 0 {
			t.Fatalf("self compare: %+v", c)
		}
	})
}

func TestCompareAntisymmetric(t *testing.T) {
	flip := map[string]string{"better": "worse", "worse": "better", "same": "same", "unknown": "unknown"}
	rapid.Check(t, func(t *rapid.T) {
		a, b := genReport(t), genReport(t)
		ab, ba := Compare(a, b), Compare(b, a)
		for i, m := range ab.Metrics {
			// Speed thresholds are relative to the before value, so "same" may not flip exactly.
			if m.Key == "download" || m.Key == "upload" {
				continue
			}
			if flip[m.Change] != ba.Metrics[i].Change {
				t.Fatalf("%s: %s vs %s", m.Key, m.Change, ba.Metrics[i].Change)
			}
		}
		if len(ab.New) != len(ba.Resolved) || len(ab.Resolved) != len(ba.New) {
			t.Fatal("new/resolved not symmetric")
		}
	})
}

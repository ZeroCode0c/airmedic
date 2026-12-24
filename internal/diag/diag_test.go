package diag

import (
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/report"
	"pgregory.net/rapid"
)

func TestHealthyReportHasNoFindings(t *testing.T) {
	if got := Diagnose(healthy()); len(got) != 0 {
		t.Fatalf("healthy report produced findings: %v", codes(got))
	}
}

type ruleCase struct {
	name   string
	mut    func(r *report.Report)
	code   string
	sev    report.Severity
	conf   report.Confidence
	absent []string // codes that must NOT appear
}

func TestRules(t *testing.T) {
	cases := []ruleCase{
		// Reachability. The original bug: a silent router had latency -1 and passed
		// `> 50` as fast. None of these may ever report the router as fine.
		{"no gateway", func(r *report.Report) { r.Network.Gateway = "" }, "no_gateway", report.Critical, report.High, nil},
		{"router filters ICMP, answers TCP", func(r *report.Report) { r.Network.GatewayICMP = none() },
			"gateway_icmp_filtered", report.Info, report.High, []string{"gateway_silent", "gateway_unreachable", "slow_wifi_link"}},
		{"router silent but internet works", func(r *report.Report) {
			r.Network.GatewayICMP, r.Network.GatewayTCP = none(), none()
		}, "gateway_silent", report.Info, report.Medium, []string{"gateway_unreachable", "internet_unreachable", "slow_wifi_link", "local_loss"}},
		{"router and internet unreachable", func(r *report.Report) {
			r.Network.GatewayICMP, r.Network.GatewayTCP = none(), none()
			r.Network.InternetICMP, r.Network.InternetTCP = none(), none()
		}, "gateway_unreachable", report.Critical, report.High, []string{"gateway_silent", "internet_unreachable"}},
		{"router -1 median counts as no answer", func(r *report.Report) {
			r.Network.GatewayICMP = measure.Of(measure.Stats(nil, 5), "ping")
			r.Network.GatewayTCP = measure.Of(measure.Stats(nil, 5), "tcp")
		}, "gateway_silent", report.Info, report.Medium, []string{"slow_wifi_link"}},
		{"internet down, router fine", func(r *report.Report) {
			r.Network.InternetICMP, r.Network.InternetTCP = none(), none()
		}, "internet_unreachable", report.Critical, report.High, []string{"upstream_latency", "high_latency"}},
		{"internet filters ICMP", func(r *report.Report) { r.Network.InternetICMP = none() },
			"internet_icmp_filtered", report.Info, report.High, []string{"internet_unreachable"}},

		// Latency and loss localisation.
		{"slow wifi hop", func(r *report.Report) { r.Network.GatewayICMP = ok(35) }, "slow_wifi_link", report.Warn, report.High, nil},
		{"jittery wifi hop", func(r *report.Report) {
			r.Network.GatewayICMP = measure.Of(measure.Stats([]float64{2, 40, 2, 40, 2}, 0), "ping")
		}, "slow_wifi_link", report.Warn, report.High, nil},
		{"slow hop measured only by TCP is medium", func(r *report.Report) {
			r.Network.GatewayICMP, r.Network.GatewayTCP = none(), ok(35)
		}, "slow_wifi_link", report.Warn, report.Medium, nil},
		{"slow hop from estimated ICMP is medium", func(r *report.Report) {
			r.Network.GatewayICMP = measure.Est(latN(35, 5, 0), "ping", "test")
		}, "slow_wifi_link", report.Warn, report.Medium, nil},
		{"local loss warn", func(r *report.Report) {
			r.Network.GatewayICMP = measure.Of(latN(3, 19, 1), "ping")
			r.Network.InternetICMP = measure.Of(latN(20, 19, 1), "ping")
		}, "local_loss", report.Warn, report.High, []string{"upstream_loss"}},
		{"local loss critical", func(r *report.Report) {
			r.Network.GatewayICMP = measure.Of(latN(3, 4, 1), "ping")
			r.Network.InternetICMP = measure.Of(latN(20, 4, 1), "ping")
		}, "local_loss", report.Critical, report.High, nil},
		{"upstream latency", func(r *report.Report) { r.Network.InternetICMP = ok(120) },
			"upstream_latency", report.Warn, report.High, []string{"slow_wifi_link", "high_latency"}},
		{"upstream loss", func(r *report.Report) { r.Network.InternetICMP = measure.Of(latN(20, 3, 2), "ping") },
			"upstream_loss", report.Critical, report.High, []string{"local_loss"}},
		{"high latency without router latency", func(r *report.Report) {
			r.Network.GatewayICMP, r.Network.GatewayTCP = none(), none()
			r.Network.InternetICMP = ok(150)
		}, "high_latency", report.Warn, report.Medium, []string{"upstream_latency"}},

		// Radio.
		{"signal unknown", func(r *report.Report) { r.Wifi.SignalDBm = measure.None[int]("no iw") },
			"signal_unknown", report.Info, report.High, []string{"weak_signal", "low_snr"}},
		{"weak signal", func(r *report.Report) { r.Wifi.SignalDBm = measure.Of(-78, "nl80211") }, "weak_signal", report.Warn, report.High, nil},
		{"very weak signal", func(r *report.Report) { r.Wifi.SignalDBm = measure.Of(-85, "nl80211") }, "weak_signal", report.Critical, report.High, nil},
		{"weak estimated signal is medium", func(r *report.Report) {
			r.Wifi.SignalDBm = measure.Est(-78, "nmcli", "percent")
		}, "weak_signal", report.Warn, report.Medium, nil},
		{"0 dBm measured is not weak", func(r *report.Report) { r.Wifi.SignalDBm = measure.Of(0, "x") }, "", "", "", []string{"weak_signal", "signal_unknown"}},
		{"low SNR", func(r *report.Report) { r.Wifi.NoiseDBm = measure.Of(-70, "nl80211") }, "low_snr", report.Warn, report.High, nil},
		{"low SNR with estimated signal", func(r *report.Report) {
			r.Wifi.SignalDBm = measure.Est(-55, "nmcli", "percent")
			r.Wifi.NoiseDBm = measure.Of(-70, "nl80211")
		}, "low_snr", report.Warn, report.Medium, nil},
		{"no SNR without noise", func(r *report.Report) { r.Wifi.NoiseDBm = measure.None[int]("n/a") }, "", "", "", []string{"low_snr"}},
		{"busy channel", func(r *report.Report) { r.Wifi.ChannelBusyPct = measure.Of(75.0, "nl80211") }, "busy_channel", report.Warn, report.High, nil},
		{"retries with good signal → interference", func(r *report.Report) { r.Wifi.RetryRatePct = measure.Of(25.0, "nl80211") },
			"retries_interference", report.Warn, report.Medium, []string{"retries_distance"}},
		{"retries with weak signal → distance", func(r *report.Report) {
			r.Wifi.RetryRatePct = measure.Of(25.0, "nl80211")
			r.Wifi.SignalDBm = measure.Of(-80, "nl80211")
		}, "retries_distance", report.Warn, report.Medium, []string{"retries_interference"}},
		{"retries without signal → low confidence", func(r *report.Report) {
			r.Wifi.RetryRatePct = measure.Of(25.0, "nl80211")
			r.Wifi.SignalDBm = measure.None[int]("n/a")
		}, "retries_interference", report.Warn, report.Low, nil},
		{"congested, no busy time", func(r *report.Report) {
			r.Congestion = report.Congestion{Level: "high", Count: 9, Weighted: f64(4.2)}
			r.Wifi.ChannelBusyPct = measure.None[float64]("no survey")
		}, "congested", report.Warn, report.Low, nil},
		{"congested with busy time", func(r *report.Report) {
			r.Congestion = report.Congestion{Level: "high", Count: 9, Weighted: f64(4.2)}
		}, "congested", report.Warn, report.Medium, nil},
		{"2.4 GHz", func(r *report.Report) { r.Wifi.Band = "2.4"; r.Wifi.Channel = 6 }, "band_24", report.Info, report.High, nil},

		// Throughput.
		{"speed failed", func(r *report.Report) { r.Speed.Download, r.Speed.Upload = 0, 0 }, "speed_failed", report.Warn, report.High, []string{"slow_download"}},
		{"download failed only", func(r *report.Report) { r.Speed.Download = 0 }, "download_failed", report.Warn, report.High, []string{"speed_failed"}},
		{"upload failed only", func(r *report.Report) { r.Speed.Upload = 0 }, "upload_failed", report.Warn, report.High, nil},
		{"slow download", func(r *report.Report) { r.Speed.Download = 4 }, "slow_download", report.Warn, report.Medium, nil},
		{"no speed test, no speed findings", func(r *report.Report) { r.Speed = nil }, "", "", "",
			[]string{"speed_failed", "slow_download", "bufferbloat_down", "bufferbloat_up"}},
		{"bufferbloat down warn", func(r *report.Report) { r.Speed.DownloadLatency = ok(70) }, "bufferbloat_down", report.Warn, report.High, nil},
		{"bufferbloat up critical", func(r *report.Report) { r.Speed.UploadLatency = ok(200) }, "bufferbloat_up", report.Critical, report.High, nil},
		{"bufferbloat with few samples is low", func(r *report.Report) {
			r.Speed.DownloadLatency = measure.Of(latN(70, 2, 0), "tcp")
		}, "bufferbloat_down", report.Warn, report.Low, nil},
		{"no bufferbloat without idle", func(r *report.Report) {
			r.Speed.IdleLatency = none()
			r.Speed.DownloadLatency = ok(300)
		}, "", "", "", []string{"bufferbloat_down"}},

		// DNS.
		{"no DNS", func(r *report.Report) { r.Network.DNS = nil }, "no_dns", report.Warn, report.Medium, nil},
		{"system DNS failing", func(r *report.Report) {
			r.DNSBench = []report.DNSBench{{Server: "system", Stats: measure.Stats(nil, 5), Failures: 5},
				{Server: "1.1.1.1", Stats: latN(15, 5, 0)}}
		}, "dns_failing", report.Critical, report.High, []string{"dns_slow", "dns_unreliable"}},
		{"system DNS unreliable", func(r *report.Report) {
			r.DNSBench = []report.DNSBench{{Server: "system", Stats: latN(15, 3, 2), Failures: 2}}
		}, "dns_unreliable", report.Warn, report.High, nil},
		{"system DNS slow", func(r *report.Report) {
			r.DNSBench = []report.DNSBench{{Server: "system", Stats: latN(90, 5, 0)},
				{Server: "8.8.8.8", Stats: latN(30, 5, 0)}, {Server: "1.1.1.1", Stats: latN(12, 5, 0)}}
		}, "dns_slow", report.Warn, report.High, nil},
		{"slow DNS but publics just as slow", func(r *report.Report) {
			r.DNSBench = []report.DNSBench{{Server: "system", Stats: latN(90, 5, 0)}, {Server: "1.1.1.1", Stats: latN(80, 5, 0)}}
		}, "", "", "", []string{"dns_slow"}},
		{"fast DNS slower than best but under absolute", func(r *report.Report) {
			r.DNSBench = []report.DNSBench{{Server: "system", Stats: latN(45, 5, 0)}, {Server: "1.1.1.1", Stats: latN(5, 5, 0)}}
		}, "", "", "", []string{"dns_slow"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := healthy()
			c.mut(&r)
			got := Diagnose(r)
			if c.code != "" {
				f := find(got, c.code)
				if f == nil {
					t.Fatalf("want %s, got %v", c.code, codes(got))
				}
				if f.Severity != c.sev || f.Confidence != c.conf {
					t.Errorf("%s: severity/confidence = %s/%s, want %s/%s", c.code, f.Severity, f.Confidence, c.sev, c.conf)
				}
				if f.Evidence == nil {
					t.Errorf("%s: nil evidence", c.code)
				}
			}
			for _, a := range c.absent {
				if find(got, a) != nil {
					t.Errorf("unexpected %s in %v", a, codes(got))
				}
			}
		})
	}
}

func TestEveryCodeIsListedAndReachable(t *testing.T) {
	// Every code a rule can emit must be in Codes (the CLI builds i18n keys from it).
	seen := map[string]bool{}
	rapid.Check(t, func(t *rapid.T) {
		for _, f := range Diagnose(genReport(t)) {
			if !slices.Contains(Codes, f.Code) {
				t.Fatalf("code %q not in Codes", f.Code)
			}
			seen[f.Code] = true
		}
	})
	if len(Codes) != len(uniq(Codes)) {
		t.Fatal("duplicate in Codes")
	}
}

func uniq(s []string) []string {
	c := slices.Clone(s)
	slices.Sort(c)
	return slices.Compact(c)
}

func TestOrderedBySeverity(t *testing.T) {
	r := healthy()
	r.Wifi.Band = "2.4"                                            // info
	r.Network.GatewayICMP = ok(35)                                 // warn
	r.Network.InternetICMP, r.Network.InternetTCP = none(), none() // critical
	got := Diagnose(r)
	if len(got) < 3 || got[0].Severity != report.Critical || got[len(got)-1].Severity != report.Info {
		t.Fatalf("not ordered: %+v", got)
	}
	rank := map[report.Severity]int{report.Critical: 0, report.Warn: 1, report.Info: 2}
	for i := 1; i < len(got); i++ {
		if rank[got[i-1].Severity] > rank[got[i].Severity] {
			t.Fatalf("order broken at %d: %v", i, codes(got))
		}
	}
}

func TestIgnoresExistingFindings(t *testing.T) {
	r := healthy()
	r.Findings = []report.Finding{{Code: "weak_signal"}}
	if got := Diagnose(r); len(got) != 0 {
		t.Fatalf("got %v", codes(got))
	}
}

// ── generators ──────────────────────────────────────────────────────

func genKind(t *rapid.T, label string) measure.Kind {
	return rapid.SampledFrom([]measure.Kind{measure.Measured, measure.Estimated, measure.Unavailable, ""}).Draw(t, label)
}

func genFloat(t *rapid.T, label string) float64 {
	return rapid.OneOf(
		rapid.Float64Range(-200, 500),
		rapid.SampledFrom([]float64{0, -1, math.NaN(), math.Inf(1), math.Inf(-1)}),
	).Draw(t, label)
}

func genLat(t *rapid.T, label string) measure.M[measure.Latency] {
	k := genKind(t, label+".kind")
	samples := rapid.SliceOfN(rapid.Float64Range(-5, 400), 0, 12).Draw(t, label+".samples")
	l := measure.Stats(samples, rapid.IntRange(0, 10).Draw(t, label+".lost"))
	if rapid.Bool().Draw(t, label+".raw") { // hand-edited files: anything goes
		l.Median, l.Jitter = genFloat(t, label+".median"), genFloat(t, label+".jitter")
	}
	return measure.M[measure.Latency]{Kind: k, Value: l, Source: "gen"}
}

func genInt(t *rapid.T, label string) measure.M[int] {
	return measure.M[int]{Kind: genKind(t, label+".kind"), Value: rapid.IntRange(-120, 10).Draw(t, label)}
}

func genF(t *rapid.T, label string) measure.M[float64] {
	return measure.M[float64]{Kind: genKind(t, label+".kind"), Value: genFloat(t, label)}
}

func genReport(t *rapid.T) report.Report {
	r := report.Report{
		Schema:   report.ReportSchema,
		Platform: rapid.SampledFrom([]string{"linux", "darwin", "windows"}).Draw(t, "platform"),
		Deep:     rapid.Bool().Draw(t, "deep"),
		Wifi: report.Wifi{
			SSID:           rapid.SampledFrom([]string{"", "Home", "Cafe"}).Draw(t, "ssid"),
			BSSID:          rapid.SampledFrom([]string{"", "aa:aa:aa:aa:aa:aa", "BB:bb:bb:bb:bb:bb"}).Draw(t, "bssid"),
			Band:           rapid.SampledFrom([]string{"", "2.4", "5", "6"}).Draw(t, "band"),
			Channel:        rapid.IntRange(0, 200).Draw(t, "channel"),
			SignalDBm:      genInt(t, "signal"),
			NoiseDBm:       genInt(t, "noise"),
			ChannelBusyPct: genF(t, "busy"),
			RetryRatePct:   genF(t, "retry"),
		},
		Congestion: report.Congestion{
			Level: rapid.SampledFrom([]string{"low", "medium", "high", "unknown", ""}).Draw(t, "level"),
			Count: rapid.IntRange(0, 30).Draw(t, "count"),
		},
		Network: report.Network{
			Gateway:      rapid.SampledFrom([]string{"", "192.0.2.1"}).Draw(t, "gw"),
			GatewayICMP:  genLat(t, "gwicmp"),
			GatewayTCP:   genLat(t, "gwtcp"),
			InternetICMP: genLat(t, "neticmp"),
			InternetTCP:  genLat(t, "nettcp"),
		},
	}
	if rapid.Bool().Draw(t, "hasWeighted") {
		w := genFloat(t, "weighted")
		r.Congestion.Weighted = &w
	}
	if rapid.Bool().Draw(t, "hasDNS") {
		r.Network.DNS = []report.DNSServer{{Address: "192.0.2.1"}}
	}
	if rapid.Bool().Draw(t, "hasSpeed") {
		r.Speed = &report.Speed{
			Download: genFloat(t, "down"), Upload: genFloat(t, "up"),
			IdleLatency: genLat(t, "idle"), DownloadLatency: genLat(t, "dl"), UploadLatency: genLat(t, "ul"),
		}
	}
	if rapid.Bool().Draw(t, "hasBench") {
		n := rapid.IntRange(0, 4).Draw(t, "nbench")
		r.DNSBench = []report.DNSBench{}
		for i := 0; i < n; i++ {
			l := genLat(t, "bench").Value
			r.DNSBench = append(r.DNSBench, report.DNSBench{
				Server:   rapid.SampledFrom([]string{"system", "1.1.1.1", "8.8.8.8"}).Draw(t, "server"),
				Stats:    l,
				Failures: rapid.IntRange(0, 5).Draw(t, "failures"),
			})
		}
	}
	n := rapid.IntRange(0, 5).Draw(t, "nfindings")
	for i := 0; i < n; i++ {
		r.Findings = append(r.Findings, report.Finding{
			Code:     rapid.SampledFrom(append([]string{""}, Codes...)).Draw(t, "fcode"),
			Severity: report.Warn,
		})
	}
	return r
}

func TestDiagnoseProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		r := genReport(t)
		a := Diagnose(r) // must not panic
		b := Diagnose(r)
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("not deterministic:\n%v\n%v", a, b)
		}
		for _, f := range a {
			if f.Code == "" || f.Evidence == nil {
				t.Fatalf("malformed finding %+v", f)
			}
			if f.Severity != report.Critical && f.Severity != report.Warn && f.Severity != report.Info {
				t.Fatalf("bad severity %+v", f)
			}
			if f.Confidence != report.High && f.Confidence != report.Medium && f.Confidence != report.Low {
				t.Fatalf("bad confidence %+v", f)
			}
		}
		// A gateway with no usable answer is never judged fast or slow by latency.
		if lat(r.Network.GatewayICMP) == nil && lat(r.Network.GatewayTCP) == nil && find(a, "slow_wifi_link") != nil {
			t.Fatal("slow_wifi_link without gateway samples")
		}
		// Unavailable signal never yields a verdict on it.
		if !r.Wifi.SignalDBm.OK() && (find(a, "weak_signal") != nil || find(a, "low_snr") != nil) {
			t.Fatal("signal verdict without a signal")
		}
	})
}

func TestDNSSlowBehindForwarderDoesNotSuggestReplacing(t *testing.T) {
	for _, c := range []struct{ addr, via string }{
		{"100.100.100.100", "tailscale"}, {"192.168.1.1", "local"}, {"9.9.9.9", ""},
	} {
		r := report.Report{Network: report.Network{DNS: []report.DNSServer{{Address: c.addr}}}}
		r.DNSBench = []report.DNSBench{
			{Server: "system", Stats: measure.Stats([]float64{120, 130, 125}, 0)},
			{Server: "1.1.1.1", Stats: measure.Stats([]float64{20, 22, 21}, 0)},
		}
		var got any = "missing"
		for _, f := range Diagnose(r) {
			if f.Code == "dns_slow" {
				got = f.Evidence["via"]
			}
		}
		want := any(c.via)
		if c.via == "" {
			want = nil
		}
		if got != want {
			t.Errorf("%s: via = %v, want %v", c.addr, got, want)
		}
	}
}

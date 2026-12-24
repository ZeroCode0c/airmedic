package diag

import (
	"testing"

	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/report"
)

func skipped() measure.M[measure.Latency] {
	return measure.NoneAs[measure.Latency](measure.Skipped, "not run")
}

func timeout() measure.M[measure.Latency] {
	return measure.NoneAs[measure.Latency](measure.Timeout, "no answer")
}

func TestOneMethodNeverConcludesUnreachable(t *testing.T) {
	cases := []ruleCase{
		{"internet: ICMP timeout, TCP not run → low confidence", func(r *report.Report) {
			r.Network.InternetICMP, r.Network.InternetTCP = timeout(), skipped()
		}, "internet_unreachable", report.Critical, report.Low, nil},
		{"internet: both fail → high confidence", func(r *report.Report) {
			r.Network.InternetICMP, r.Network.InternetTCP = timeout(), timeout()
		}, "internet_unreachable", report.Critical, report.High, nil},
		{"internet: ICMP fails, TCP works → filtered, not down", func(r *report.Report) {
			r.Network.InternetICMP = timeout()
		}, "internet_icmp_filtered", report.Info, report.High, []string{"internet_unreachable"}},
		{"internet: TCP fails, ICMP works", func(r *report.Report) {
			r.Network.InternetTCP = timeout()
		}, "internet_tcp_failed", report.Warn, report.Medium, []string{"internet_unreachable"}},
		{"internet: both skipped → nothing", func(r *report.Report) {
			r.Network.InternetICMP, r.Network.InternetTCP = skipped(), skipped()
		}, "", "", "", []string{"internet_unreachable", "internet_icmp_filtered", "internet_tcp_failed", "upstream_latency", "upstream_loss"}},
		{"gateway: ICMP timeout, TCP not run → low confidence", func(r *report.Report) {
			r.Network.GatewayICMP, r.Network.GatewayTCP = timeout(), skipped()
			r.Network.InternetICMP, r.Network.InternetTCP = timeout(), timeout()
		}, "gateway_unreachable", report.Critical, report.Low, nil},
		{"gateway: both skipped → nothing", func(r *report.Report) {
			r.Network.GatewayICMP, r.Network.GatewayTCP = skipped(), skipped()
		}, "", "", "", []string{"gateway_unreachable", "gateway_silent", "gateway_icmp_filtered", "slow_wifi_link", "local_loss"}},
		{"gateway: ICMP skipped, TCP fine → no filtered claim", func(r *report.Report) {
			r.Network.GatewayICMP = skipped()
		}, "", "", "", []string{"gateway_icmp_filtered"}},
		{"signal skipped → no signal finding", func(r *report.Report) {
			r.Wifi.SignalDBm = measure.NoneAs[int](measure.Skipped, "x")
		}, "", "", "", []string{"signal_unknown"}},
		{"signal unsupported → signal_unknown", func(r *report.Report) {
			r.Wifi.SignalDBm = measure.NoneAs[int](measure.Unsupported, "driver")
		}, "signal_unknown", report.Info, report.High, nil},
		{"radio counters skipped → nothing", func(r *report.Report) {
			r.Wifi.ChannelBusyPct = measure.NoneAs[float64](measure.Skipped, "x")
			r.Wifi.RetryRatePct = measure.NoneAs[float64](measure.Skipped, "x")
		}, "", "", "", []string{"busy_channel", "retries_interference", "retries_distance"}},
		{"bufferbloat latency skipped → nothing", func(r *report.Report) {
			r.Speed.DownloadLatency = skipped()
			r.Speed.UploadLatency = skipped()
		}, "", "", "", []string{"bufferbloat_down", "bufferbloat_up"}},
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
					t.Errorf("%s: %s/%s, want %s/%s", c.code, f.Severity, f.Confidence, c.sev, c.conf)
				}
			}
			for _, a := range c.absent {
				if find(got, a) != nil {
					t.Errorf("unexpected %s in %v", a, codes(got))
				}
			}
		})
	}
	// The failed methods are named in the evidence.
	r := healthy()
	r.Network.InternetICMP, r.Network.InternetTCP = timeout(), skipped()
	if f := find(Diagnose(r), "internet_unreachable"); f == nil || f.Evidence["failed"] != "icmp" {
		t.Fatalf("evidence %+v", f)
	}
}

func TestCapabilities(t *testing.T) {
	r := healthy()
	r.Wifi.ChannelBusyPct = measure.NoneAs[float64](measure.Unsupported, "driver gives no survey")
	r.Network.GatewayICMP = r.Network.GatewayICMP.Via("udp4 echo")
	r.Speed = nil
	caps := Capabilities(r)
	if len(caps) != len(CapabilityNames) {
		t.Fatalf("%d caps", len(caps))
	}
	by := map[string]Capability{}
	for i, c := range caps {
		if c.Name != CapabilityNames[i] {
			t.Fatalf("order: %s at %d", c.Name, i)
		}
		by[c.Name] = c
	}
	check := func(name string, kind measure.Kind) {
		t.Helper()
		if by[name].Kind != kind {
			t.Errorf("%s: %s, want %s", name, by[name].Kind, kind)
		}
	}
	check("signal", measure.Measured)
	check("channel_busy", measure.Unsupported)
	check("neighbors", measure.Measured)
	check("dns_bench", measure.Skipped)
	check("speed", measure.Skipped)
	check("bufferbloat", measure.Skipped)
	if by["channel_busy"].Reason == "" || by["gateway_icmp"].Method != "udp4 echo" || by["signal"].Source != "nl80211" {
		t.Errorf("details lost: %+v", by)
	}

	r = healthy()
	r.Deep = true
	r.Wifi.Neighbors = nil
	r.DNSBench = []report.DNSBench{{Server: "system", Stats: measure.Stats(nil, 5)}}
	r.Speed.Download, r.Speed.Upload = 0, 0
	by = map[string]Capability{}
	for _, c := range Capabilities(r) {
		by[c.Name] = c
	}
	check("neighbors", measure.Unsupported)
	check("dns_bench", measure.Failed)
	check("speed", measure.Failed)
	check("bufferbloat", measure.Measured)
	// A zero-value measurement (missing in an old report) reads as unavailable.
	var empty report.Report
	for _, c := range Capabilities(empty) {
		if c.Kind == "" {
			t.Fatalf("%s has empty kind", c.Name)
		}
	}
}

package diag

import (
	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/report"
)

// latN builds latency stats with n samples equal to ms (jitter 0) and lost probes.
func latN(ms float64, n, lost int) measure.Latency {
	s := make([]float64, n)
	for i := range s {
		s[i] = ms
	}
	return measure.Stats(s, lost)
}

func ok(ms float64) measure.M[measure.Latency] { return measure.Of(latN(ms, 5, 0), "test") }

func none() measure.M[measure.Latency] { return measure.None[measure.Latency]("no answer") }

func f64(v float64) *float64 { return &v }

// healthy is a report on which Diagnose finds nothing.
func healthy() report.Report {
	return report.Report{
		Schema: report.ReportSchema, Version: "test", CreatedAt: "2026-01-01T00:00:00Z", Platform: "linux",
		Wifi: report.Wifi{
			SSID: "Home", Iface: "wlan0", Band: "5", Channel: 36, Security: "WPA2", BSSID: "aa:bb:cc:dd:ee:ff",
			SignalDBm:      measure.Of(-55, "nl80211"),
			NoiseDBm:       measure.Of(-95, "nl80211"),
			ChannelBusyPct: measure.Of(20.0, "nl80211"),
			RetryRatePct:   measure.Of(3.0, "nl80211"),
			Neighbors:      []report.Neighbor{},
		},
		Congestion: report.Congestion{Level: "low", Count: 0, Weighted: f64(0)},
		Network: report.Network{
			LocalIP: "192.0.2.10", Gateway: "192.0.2.1",
			GatewayICMP: ok(3), GatewayTCP: ok(4),
			InternetICMP: ok(20), InternetTCP: ok(22),
			DNS: []report.DNSServer{{Address: "192.0.2.1", Provider: "router"}},
		},
		Speed: &report.Speed{
			Download: 200, Upload: 50,
			IdleLatency: ok(20), DownloadLatency: ok(25), UploadLatency: ok(26),
		},
		Findings: []report.Finding{},
	}
}

func codes(fs []report.Finding) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Code
	}
	return out
}

func find(fs []report.Finding, code string) *report.Finding {
	for i := range fs {
		if fs[i].Code == code {
			return &fs[i]
		}
	}
	return nil
}

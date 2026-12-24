package diag

import (
	"fmt"
	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/report"
)

// Capability is what this machine could measure, and how, in one report.
// Capabilities are discovered from the measurements, never assumed per OS.
type Capability struct {
	Name   string       `json:"name"`
	Kind   measure.Kind `json:"kind"`
	Source string       `json:"source,omitempty"`
	Method string       `json:"method,omitempty"`
	Reason string       `json:"reason,omitempty"`
}

// CapabilityNames lists Capabilities' names in order (i18n: capabilities.<name>).
var CapabilityNames = []string{
	"signal", "noise", "channel_busy", "retry_rate", "neighbors",
	"gateway_icmp", "gateway_tcp", "internet_icmp", "internet_tcp",
	"dns_bench", "speed", "bufferbloat",
}

func capOf[T any](name string, m measure.M[T]) Capability {
	kind := m.Kind
	if kind == "" {
		kind = measure.Unavailable
	}
	return Capability{Name: name, Kind: kind, Source: m.Source, Method: m.Method, Reason: m.Reason}
}

// Capabilities lists, for each kind of measurement, whether this report has it.
func Capabilities(r report.Report) []Capability {
	n := r.Network
	out := []Capability{
		capOf("signal", r.Wifi.SignalDBm),
		capOf("noise", r.Wifi.NoiseDBm),
		capOf("channel_busy", r.Wifi.ChannelBusyPct),
		capOf("retry_rate", r.Wifi.RetryRatePct),
	}
	if r.Wifi.Neighbors != nil {
		out = append(out, Capability{Name: "neighbors", Kind: measure.Measured, Source: "scan", Method: fmt.Sprintf("%d APs", len(r.Wifi.Neighbors))})
	} else {
		out = append(out, Capability{Name: "neighbors", Kind: measure.Unsupported, Reason: "no scan results"})
	}
	out = append(out,
		capOf("gateway_icmp", n.GatewayICMP),
		capOf("gateway_tcp", n.GatewayTCP),
		capOf("internet_icmp", n.InternetICMP),
		capOf("internet_tcp", n.InternetTCP),
	)
	switch {
	case r.DNSBench == nil && !r.Deep:
		out = append(out, Capability{Name: "dns_bench", Kind: measure.Skipped, Reason: "not --deep"})
	case r.DNSBench == nil || len(r.DNSBench) == 0:
		out = append(out, Capability{Name: "dns_bench", Kind: measure.Failed, Reason: "no resolver benchmarked"})
	default:
		kind, reason := measure.Kind(measure.Failed), "no resolver answered"
		for _, d := range r.DNSBench {
			if d.Stats.Median >= 0 {
				kind, reason = measure.Measured, ""
				break
			}
		}
		out = append(out, Capability{Name: "dns_bench", Kind: kind, Reason: reason})
	}
	if s := r.Speed; s == nil {
		out = append(out,
			Capability{Name: "speed", Kind: measure.Skipped, Reason: "--no-speed"},
			Capability{Name: "bufferbloat", Kind: measure.Skipped, Reason: "--no-speed"})
	} else {
		if s.Download > 0 || s.Upload > 0 {
			out = append(out, Capability{Name: "speed", Kind: measure.Measured})
		} else {
			out = append(out, Capability{Name: "speed", Kind: measure.Failed, Reason: "speed test failed"})
		}
		bb := capOf("bufferbloat", s.DownloadLatency)
		if bb.Kind != measure.Measured && bb.Kind != measure.Estimated && s.UploadLatency.OK() {
			bb = capOf("bufferbloat", s.UploadLatency)
		}
		out = append(out, bb)
	}
	return out
}

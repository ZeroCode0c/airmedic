// Package diag turns measurements into conclusions. Each rule pins a problem on one
// part of the path (radio link, router, upstream, DNS, load), using only the evidence
// it has, and says how sure it is. Nothing here reads translated text or prints:
// a Finding's Code is the i18n key doctor.f.<code>, rendered by the CLI.
package diag

import (
	"math"
	"net/netip"
	"sort"
	"strings"

	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/report"
)

// Thresholds, in one place so they can be reviewed (and argued about).
var T = struct {
	WeakSignal, VeryWeakSignal   int     // dBm
	LowSNR                       int     // dB
	GatewaySlow, GatewayJitter   float64 // ms: a healthy Wi-Fi hop to the router takes a few ms
	UpstreamAdded                float64 // ms added beyond the router
	InternetSlow                 float64 // ms, used when the router's latency is unknown
	LossWarn, LossCritical       float64 // share of probes lost
	ChannelBusy                  float64 // %
	Retries                      float64 // % of transmitted packets retried
	BufferbloatWarn              float64 // ms added under load
	BufferbloatCritical          float64
	SlowDownload                 float64 // Mbps
	DNSSlowerBy, DNSSlowAbsolute float64 // ms
	BufferbloatMinSamples        int     // fewer samples under load → low confidence
}{
	WeakSignal: -75, VeryWeakSignal: -82,
	LowSNR:      20,
	GatewaySlow: 20, GatewayJitter: 15,
	UpstreamAdded: 60,
	InternetSlow:  100,
	LossWarn:      0.02, LossCritical: 0.1,
	ChannelBusy:     60,
	Retries:         15,
	BufferbloatWarn: 30, BufferbloatCritical: 100,
	SlowDownload: 10,
	DNSSlowerBy:  30, DNSSlowAbsolute: 50,
	BufferbloatMinSamples: 5,
}

// Codes lists every finding code Diagnose can emit, for i18n keys doctor.f.<code>.
var Codes = []string{
	"no_gateway", "gateway_unreachable", "gateway_silent", "gateway_icmp_filtered",
	"internet_unreachable", "internet_icmp_filtered", "internet_tcp_failed",
	"slow_wifi_link", "local_loss", "upstream_latency", "upstream_loss", "high_latency",
	"signal_unknown", "weak_signal", "low_snr", "busy_channel",
	"retries_distance", "retries_interference", "congested", "band_24",
	"speed_failed", "download_failed", "upload_failed", "slow_download",
	"bufferbloat_down", "bufferbloat_up",
	"no_dns", "dns_failing", "dns_unreliable", "dns_slow",
}

// lat returns the stats of a latency measurement, or nil when there is no usable sample.
func lat(m measure.M[measure.Latency]) *measure.Latency {
	if !m.OK() || m.Value.Median < 0 || isBad(m.Value.Median) {
		return nil
	}
	v := m.Value
	return &v
}

func isBad(f float64) bool { return math.IsNaN(f) || math.IsInf(f, 0) }

// tried returns the methods ("icmp", "tcp") that were attempted and those that got
// no usable answer.
func tried(icmp, tcp measure.M[measure.Latency]) (attempted, failed []string) {
	for _, p := range []struct {
		name string
		m    measure.M[measure.Latency]
	}{{"icmp", icmp}, {"tcp", tcp}} {
		if p.m.Kind == measure.Skipped {
			continue
		}
		attempted = append(attempted, p.name)
		if lat(p.m) == nil {
			failed = append(failed, p.name)
		}
	}
	return attempted, failed
}

// kindOf reads a zero Kind (field missing in an old report) as Unavailable.
func kindOf(k measure.Kind) measure.Kind {
	if k == "" {
		return measure.Unavailable
	}
	return k
}

func join(s []string) string { return strings.Join(s, ",") }

func lossRatio(l *measure.Latency) float64 {
	if l == nil {
		return 1
	}
	return l.LossRatio()
}

// confOf: any unavailable input → low; any estimate → medium; all measured → high.
func confOf(kinds ...measure.Kind) report.Confidence {
	c := report.High
	for _, k := range kinds {
		switch k {
		case measure.Measured:
		case measure.Estimated:
			c = report.Medium
		default:
			return report.Low
		}
	}
	return c
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

var severityOrder = map[report.Severity]int{report.Critical: 0, report.Warn: 1, report.Info: 2}

// Diagnose derives findings from a report (its Findings field is ignored), most severe
// first; findings of equal severity keep rule order. It never panics and is
// deterministic.
func Diagnose(r report.Report) []report.Finding {
	out := []report.Finding{}
	add := func(code string, sev report.Severity, conf report.Confidence, ev map[string]any) {
		if ev == nil {
			ev = map[string]any{}
		}
		for k, v := range ev { // NaN/Inf from a hand-edited report would break JSON output
			if f, isF := v.(float64); isF && isBad(f) {
				ev[k] = nil
			}
		}
		out = append(out, report.Finding{Code: code, Severity: sev, Confidence: conf, Evidence: ev})
	}

	// ── Reachability: who answers at all ──────────────────────────────
	n := r.Network
	gwICMP, gwTCP := lat(n.GatewayICMP), lat(n.GatewayTCP)
	netICMP, netTCP := lat(n.InternetICMP), lat(n.InternetTCP)
	gw, gwKind := gwICMP, n.GatewayICMP.Kind
	if gw == nil {
		gw, gwKind = gwTCP, n.GatewayTCP.Kind
	}
	net := netICMP
	if net == nil {
		net = netTCP
	}

	// Neither method alone decides that something is unreachable: ICMP is often
	// filtered and a TCP port may be closed. A failure only counts when the probe was
	// attempted (not Skipped), and confidence drops when one method was not run.
	gwTried, gwFailed := tried(n.GatewayICMP, n.GatewayTCP)
	netTried, netFailed := tried(n.InternetICMP, n.InternetTCP)

	switch {
	case n.Gateway == "":
		add("no_gateway", report.Critical, report.High, nil)
	case gw == nil && len(gwTried) > 0 && net != nil:
		// The router answers neither ping nor TCP, yet the internet works: it is just quiet.
		add("gateway_silent", report.Info, report.Medium, map[string]any{"gateway": n.Gateway, "failed": join(gwFailed)})
	case gw == nil && len(gwTried) > 0:
		conf := report.High
		if len(gwTried) < 2 {
			conf = report.Low
		}
		add("gateway_unreachable", report.Critical, conf, map[string]any{"gateway": n.Gateway, "failed": join(gwFailed)})
	case gwICMP == nil && n.GatewayICMP.Kind != measure.Skipped && gwTCP != nil:
		add("gateway_icmp_filtered", report.Info, report.High,
			map[string]any{"gateway": n.Gateway, "tcpMs": gwTCP.Median})
	}

	switch {
	case n.Gateway != "" && gw != nil && net == nil && len(netTried) > 0:
		conf := report.High
		if len(netTried) < 2 {
			conf = report.Low
		}
		add("internet_unreachable", report.Critical, conf,
			map[string]any{"gatewayMs": gw.Median, "failed": join(netFailed)})
	case netICMP == nil && n.InternetICMP.Kind != measure.Skipped && netTCP != nil:
		add("internet_icmp_filtered", report.Info, report.High, map[string]any{"tcpMs": netTCP.Median})
	case netTCP == nil && n.InternetTCP.Kind != measure.Skipped && netICMP != nil:
		// Ping works but HTTPS cannot connect: a firewall, proxy or captive portal.
		add("internet_tcp_failed", report.Warn, report.Medium, map[string]any{"icmpMs": netICMP.Median})
	}

	// ── Where latency and loss come from ──────────────────────────────
	if gw != nil {
		if gw.Median > T.GatewaySlow || gw.Jitter > T.GatewayJitter {
			conf := confOf(gwKind)
			if gwICMP == nil && conf == report.High {
				// A router's TCP stack can answer slower than its forwarding path.
				conf = report.Medium
			}
			add("slow_wifi_link", report.Warn, conf, map[string]any{"gatewayMs": gw.Median, "jitterMs": gw.Jitter})
		}
		if loss := lossRatio(gw); loss >= T.LossWarn {
			sev := report.Warn
			if loss >= T.LossCritical {
				sev = report.Critical
			}
			add("local_loss", sev, report.High, map[string]any{"lossPct": math.Round(loss * 100)})
		}
	}
	if gw != nil && net != nil {
		if added := net.Median - gw.Median; added > T.UpstreamAdded {
			add("upstream_latency", report.Warn, report.High,
				map[string]any{"gatewayMs": gw.Median, "internetMs": net.Median, "addedMs": math.Round(added)})
		}
		if extra := lossRatio(net) - lossRatio(gw); extra >= T.LossWarn {
			sev := report.Warn
			if extra >= T.LossCritical {
				sev = report.Critical
			}
			add("upstream_loss", sev, report.High,
				map[string]any{"lossPct": math.Round(lossRatio(net) * 100), "localLossPct": math.Round(lossRatio(gw) * 100)})
		}
	} else if net != nil && net.Median > T.InternetSlow {
		add("high_latency", report.Warn, report.Medium, map[string]any{"internetMs": net.Median})
	}

	// ── Radio ──────────────────────────────────────────────────────────
	w := r.Wifi
	signal, hasSignal := w.SignalDBm.Get()
	noise, hasNoise := w.NoiseDBm.Get()
	busy, hasBusy := w.ChannelBusyPct.Get()
	retries, hasRetries := w.RetryRatePct.Get()
	hasBusy = hasBusy && !isBad(busy)
	hasRetries = hasRetries && !isBad(retries)

	if !hasSignal && w.SignalDBm.Kind != measure.Skipped {
		var reason any
		if w.SignalDBm.Reason != "" {
			reason = w.SignalDBm.Reason
		}
		add("signal_unknown", report.Info, report.High, map[string]any{"reason": reason, "kind": string(kindOf(w.SignalDBm.Kind))})
	} else if signal < T.WeakSignal {
		sev := report.Warn
		if signal < T.VeryWeakSignal {
			sev = report.Critical
		}
		add("weak_signal", sev, confOf(w.SignalDBm.Kind), map[string]any{"signalDbm": signal})
	}
	if hasSignal && hasNoise && signal-noise < T.LowSNR {
		add("low_snr", report.Warn, confOf(w.SignalDBm.Kind, w.NoiseDBm.Kind),
			map[string]any{"snrDb": signal - noise, "noiseDbm": noise})
	}
	if hasBusy && busy > T.ChannelBusy {
		add("busy_channel", report.Warn, confOf(w.ChannelBusyPct.Kind), map[string]any{"busyPct": round1(busy)})
	}
	if hasRetries && retries > T.Retries {
		// Many retries with a good signal point at interference; with a weak one, at distance.
		code := "retries_interference"
		if hasSignal && signal < T.WeakSignal {
			code = "retries_distance"
		}
		conf := report.Medium
		var sig any
		if hasSignal {
			sig = signal
		} else {
			conf = report.Low
		}
		add(code, report.Warn, conf, map[string]any{"retryPct": round1(retries), "signalDbm": sig})
	}
	if r.Congestion.Level == "high" {
		conf := report.Low // density alone is a weak proxy
		var busyEv, score any
		if hasBusy {
			conf, busyEv = report.Medium, round1(busy)
		}
		if r.Congestion.Weighted != nil {
			score = *r.Congestion.Weighted
		}
		add("congested", report.Warn, conf,
			map[string]any{"neighbours": r.Congestion.Count, "score": score, "busyPct": busyEv})
	}
	if w.Band == "2.4" {
		add("band_24", report.Info, report.High, nil)
	}

	// ── Throughput and bufferbloat ────────────────────────────────────
	if s := r.Speed; s != nil {
		down, up := s.Download > 0 && !isBad(s.Download), s.Upload > 0 && !isBad(s.Upload)
		switch {
		case !down && !up:
			add("speed_failed", report.Warn, report.High, nil)
		case !down:
			add("download_failed", report.Warn, report.High, map[string]any{"uploadMbps": s.Upload})
		case !up:
			add("upload_failed", report.Warn, report.High, map[string]any{"downloadMbps": s.Download})
		}
		if down && s.Download < T.SlowDownload {
			add("slow_download", report.Warn, report.Medium, map[string]any{"downloadMbps": s.Download})
		}
		idle := lat(s.IdleLatency)
		for _, dir := range []struct {
			code string
			m    measure.M[measure.Latency]
		}{{"bufferbloat_down", s.DownloadLatency}, {"bufferbloat_up", s.UploadLatency}} {
			loaded := lat(dir.m)
			if idle == nil || loaded == nil {
				continue
			}
			if added := loaded.Median - idle.Median; added > T.BufferbloatWarn {
				sev := report.Warn
				if added > T.BufferbloatCritical {
					sev = report.Critical
				}
				conf := report.High
				if len(loaded.Samples) < T.BufferbloatMinSamples {
					conf = report.Low
				}
				add(dir.code, sev, conf,
					map[string]any{"idleMs": idle.Median, "loadedMs": loaded.Median, "addedMs": math.Round(added)})
			}
		}
	}

	// ── DNS ───────────────────────────────────────────────────────────
	if len(n.DNS) == 0 {
		add("no_dns", report.Warn, report.Medium, nil)
	}
	if r.DNSBench != nil {
		var system *report.DNSBench
		var best *report.DNSBench
		for i := range r.DNSBench {
			d := &r.DNSBench[i]
			if d.Server == "system" {
				if system == nil {
					system = d
				}
				continue
			}
			if d.Stats.Median >= 0 && !isBad(d.Stats.Median) && (best == nil || d.Stats.Median < best.Stats.Median) {
				best = d
			}
		}
		if system != nil {
			sysOK := system.Stats.Median >= 0 && !isBad(system.Stats.Median)
			switch {
			case !sysOK:
				add("dns_failing", report.Critical, report.High, map[string]any{"failures": system.Failures})
			case system.Failures >= 2:
				add("dns_unreliable", report.Warn, report.High, map[string]any{"failures": system.Failures})
			}
			if sysOK && best != nil && system.Stats.Median > T.DNSSlowAbsolute &&
				system.Stats.Median-best.Stats.Median > T.DNSSlowerBy {
				ev := map[string]any{"systemMs": system.Stats.Median, "bestMs": best.Stats.Median, "best": best.Server}
				// A local forwarder (Tailscale MagicDNS, a Pi-hole…) resolves private names:
				// replacing it would break them, the fix is to change its upstream.
				if via := forwarder(r.Network.DNS); via != "" {
					ev["via"] = via
				}
				add("dns_slow", report.Warn, report.High, ev)
			}
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		return severityOrder[out[i].Severity] < severityOrder[out[j].Severity]
	})
	return out
}

// forwarder names the local resolver in front of the system DNS, if it is one
// that must not be replaced: "tailscale" for MagicDNS, "local" for a LAN/loopback one.
func forwarder(servers []report.DNSServer) string {
	for _, d := range servers {
		switch {
		case d.Address == "100.100.100.100" || d.Address == "fd7a:115c:a1e0::53":
			return "tailscale"
		}
	}
	for _, d := range servers {
		if ip, err := netip.ParseAddr(d.Address); err == nil && (ip.IsPrivate() || ip.IsLoopback()) {
			return "local"
		}
	}
	return ""
}

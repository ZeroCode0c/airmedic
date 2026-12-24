package diag

import (
	"context"
	"sync"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/report"
)

// Options of a doctor run.
type Options struct {
	Deep    bool               // DNS benchmark (radio counters are always tried)
	Speed   bool               // speed test with latency under load
	Version string             // airmedic version, written into the report
	OnPhase func(phase string) // wifi, network, latency, download, upload; called sequentially
}

// Deps are the data sources Collect uses. DefaultDeps wires the real ones; tests
// pass fakes. Each function returns its own measure.M, so Collect never invents
// a value.
type Deps struct {
	Now      func() time.Time
	Platform string

	// Wifi returns the link with its radio fields filled except the counters below,
	// and the frequency (MHz, 0 = unknown). Not connected: empty SSID and Iface.
	Wifi        func(ctx context.Context) (w report.Wifi, freqMHz int, err error)
	ChannelBusy func(ctx context.Context, iface string, freqMHz int) measure.M[float64]
	RetryRate   func(ctx context.Context, iface string, window time.Duration) measure.M[float64]
	Congestion  func(channel int, band string, n []report.Neighbor) report.Congestion

	LocalIP    func(ctx context.Context) string
	Gateway    func(ctx context.Context) string
	ICMP       func(ctx context.Context, host string, count int, interval time.Duration) measure.M[measure.Latency]
	TCP        func(ctx context.Context, host string, port, count int, interval time.Duration) measure.M[measure.Latency]
	GatewayTCP func(ctx context.Context, gw string, count int) (int, measure.M[measure.Latency])

	DNSServers  func(ctx context.Context) []string
	DescribeDNS func(server string) string
	DNSBench    func(ctx context.Context, server string, count int) (measure.Latency, int)

	// Speed runs the speed test, calling onPhase("latency"|"download"|"upload").
	Speed func(ctx context.Context, onPhase func(string)) (report.Speed, error)
}

// Targets and sample counts of a doctor run.
var (
	InternetHost    = "1.1.1.1"
	InternetTCPPort = 443
	ProbeCount      = 5
	ProbeInterval   = 200 * time.Millisecond
	DNSBenchServers = []string{"system", "1.1.1.1", "8.8.8.8", "9.9.9.9"}
	DNSBenchCount   = 5
	RetryRateWindow = 2 * time.Second
)

// CollectWith measures everything and fills Findings. Independent probes (Wi-Fi,
// router, internet, DNS benchmark) run concurrently; the speed test runs alone
// afterwards so its load does not skew them, and the radio counters are sampled
// while it downloads (retries need traffic to mean anything). The password is
// never read: a diagnosis does not need it.
func CollectWith(ctx context.Context, opt Options, d Deps) (report.Report, error) {
	phase := opt.OnPhase
	if phase == nil {
		phase = func(string) {}
	}
	now := time.Now
	if d.Now != nil {
		now = d.Now
	}
	r := report.Report{
		Schema: report.ReportSchema, Version: opt.Version, Platform: d.Platform, Deep: opt.Deep,
		CreatedAt: now().UTC().Format(time.RFC3339), Findings: []report.Finding{},
	}

	phase("wifi")
	var freq int
	w, freq, err := d.Wifi(ctx)
	switch {
	case err != nil:
		reason := err.Error()
		w = report.Wifi{
			SignalDBm:      measure.NoneAs[int](measure.Failed, reason),
			NoiseDBm:       measure.NoneAs[int](measure.Failed, reason),
			ChannelBusyPct: measure.NoneAs[float64](measure.Failed, reason),
			RetryRatePct:   measure.NoneAs[float64](measure.Failed, reason),
		}
	case w.Iface == "" && w.SSID == "":
		const reason = "not connected to Wi-Fi"
		w.SignalDBm = measure.NoneAs[int](measure.Skipped, reason)
		w.NoiseDBm = measure.NoneAs[int](measure.Skipped, reason)
		w.ChannelBusyPct = measure.NoneAs[float64](measure.Skipped, reason)
		w.RetryRatePct = measure.NoneAs[float64](measure.Skipped, reason)
	}
	r.Wifi = w
	if d.Congestion != nil {
		r.Congestion = d.Congestion(w.Channel, w.Band, w.Neighbors)
	} else {
		r.Congestion = report.Congestion{Level: "unknown"}
	}
	radioIface := ""
	if err == nil && w.Iface != "" {
		radioIface = w.Iface
	}

	phase("network")
	r.Network.Gateway = d.Gateway(ctx)
	gw := r.Network.Gateway
	var wg sync.WaitGroup
	goRun := func(f func()) { wg.Add(1); go func() { defer wg.Done(); f() }() }

	goRun(func() { r.Network.LocalIP = d.LocalIP(ctx) })
	if gw != "" {
		goRun(func() { r.Network.GatewayICMP = d.ICMP(ctx, gw, ProbeCount, ProbeInterval) })
		goRun(func() { _, r.Network.GatewayTCP = d.GatewayTCP(ctx, gw, ProbeCount) })
	} else {
		r.Network.GatewayICMP = measure.NoneAs[measure.Latency](measure.Skipped, "no default gateway")
		r.Network.GatewayTCP = measure.NoneAs[measure.Latency](measure.Skipped, "no default gateway")
	}
	goRun(func() { r.Network.InternetICMP = d.ICMP(ctx, InternetHost, ProbeCount, ProbeInterval) })
	goRun(func() {
		r.Network.InternetTCP = d.TCP(ctx, InternetHost, InternetTCPPort, ProbeCount, ProbeInterval)
	})
	goRun(func() {
		servers := d.DNSServers(ctx)
		list := make([]report.DNSServer, 0, len(servers))
		for _, s := range servers {
			list = append(list, report.DNSServer{Address: s, Provider: describe(d, s)})
		}
		r.Network.DNS = list
	})
	if opt.Deep {
		bench := make([]report.DNSBench, len(DNSBenchServers))
		for i, s := range DNSBenchServers {
			goRun(func() {
				stats, failures := d.DNSBench(ctx, s, DNSBenchCount)
				provider := "system"
				if s != "system" {
					provider = describe(d, s)
				}
				bench[i] = report.DNSBench{Server: s, Provider: provider, Stats: stats, Failures: failures}
			})
		}
		wg.Wait()
		r.DNSBench = bench
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return r, err
	}

	// Radio counters: during the download when there is one, else at idle.
	var radio sync.WaitGroup
	sampleRadio := func() {
		if radioIface == "" {
			return
		}
		radio.Add(2)
		go func() { defer radio.Done(); r.Wifi.ChannelBusyPct = d.ChannelBusy(ctx, radioIface, freq) }()
		go func() { defer radio.Done(); r.Wifi.RetryRatePct = d.RetryRate(ctx, radioIface, RetryRateWindow) }()
	}

	if opt.Speed && d.Speed != nil {
		started := false
		s, _ := d.Speed(ctx, func(p string) {
			phase(p)
			if p == "download" && !started {
				started = true
				sampleRadio()
			}
		})
		if !started {
			sampleRadio()
		}
		r.Speed = &s
	} else {
		sampleRadio()
	}
	radio.Wait()
	if err := ctx.Err(); err != nil {
		return r, err
	}

	r.Findings = Diagnose(r)
	return r, nil
}

func describe(d Deps, server string) string {
	if d.DescribeDNS == nil {
		return ""
	}
	return d.DescribeDNS(server)
}

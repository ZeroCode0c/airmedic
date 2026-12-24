package diag

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/report"
)

type fake struct {
	mu          sync.Mutex
	phases      []string
	radioDuring string // phase active when the radio was sampled
	current     string
	speedCalls  int32
	benchCalls  int32
	inFlight    int32
	maxInFlight int32
	wifiErr     error
	gateway     string
	notOnWifi   bool
}

func (f *fake) enter() func() {
	n := atomic.AddInt32(&f.inFlight, 1)
	for {
		m := atomic.LoadInt32(&f.maxInFlight)
		if n <= m || atomic.CompareAndSwapInt32(&f.maxInFlight, m, n) {
			break
		}
	}
	time.Sleep(20 * time.Millisecond)
	return func() { atomic.AddInt32(&f.inFlight, -1) }
}

func (f *fake) deps() Deps {
	return Deps{
		Now:      func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
		Platform: "linux",
		Wifi: func(context.Context) (report.Wifi, int, error) {
			if f.wifiErr != nil {
				return report.Wifi{}, 0, f.wifiErr
			}
			if f.notOnWifi {
				return report.Wifi{SignalDBm: measure.None[int]("x")}, 0, nil
			}
			w := healthy().Wifi
			w.ChannelBusyPct = measure.NoneAs[float64](measure.Skipped, "not sampled")
			w.RetryRatePct = measure.NoneAs[float64](measure.Skipped, "not sampled")
			return w, 5180, nil
		},
		ChannelBusy: func(_ context.Context, iface string, freq int) measure.M[float64] {
			f.mu.Lock()
			f.radioDuring = f.current
			f.mu.Unlock()
			if iface != "wlan0" || freq != 5180 {
				return measure.None[float64]("wrong args")
			}
			return measure.Of(20.0, "nl80211")
		},
		RetryRate: func(context.Context, string, time.Duration) measure.M[float64] {
			return measure.NoneAs[float64](measure.Unsupported, "driver does not count retries")
		},
		Congestion: func(int, string, []report.Neighbor) report.Congestion {
			return report.Congestion{Level: "low", Weighted: f64(0)}
		},
		LocalIP: func(context.Context) string { return "192.0.2.10" },
		Gateway: func(context.Context) string { return f.gateway },
		ICMP: func(_ context.Context, host string, _ int, _ time.Duration) measure.M[measure.Latency] {
			defer f.enter()()
			if host == InternetHost {
				return ok(20)
			}
			return ok(3)
		},
		TCP: func(context.Context, string, int, int, time.Duration) measure.M[measure.Latency] {
			defer f.enter()()
			return ok(22)
		},
		GatewayTCP: func(context.Context, string, int) (int, measure.M[measure.Latency]) {
			defer f.enter()()
			return 53, ok(4)
		},
		DNSServers:  func(context.Context) []string { return []string{"1.1.1.1"} },
		DescribeDNS: func(s string) string { return map[string]string{"1.1.1.1": "Cloudflare"}[s] },
		DNSBench: func(_ context.Context, s string, _ int) (measure.Latency, int) {
			defer f.enter()()
			atomic.AddInt32(&f.benchCalls, 1)
			return latN(15, 5, 0), 0
		},
		Speed: func(_ context.Context, onPhase func(string)) (report.Speed, error) {
			atomic.AddInt32(&f.speedCalls, 1)
			for _, p := range []string{"latency", "download", "upload"} {
				f.mu.Lock()
				f.current = p
				f.mu.Unlock()
				onPhase(p)
				time.Sleep(5 * time.Millisecond)
			}
			s := *healthy().Speed
			return s, nil
		},
	}
}

func TestCollectFull(t *testing.T) {
	f := &fake{gateway: "192.0.2.1"}
	var phases []string
	r, err := CollectWith(context.Background(), Options{Deep: true, Speed: true, Version: "9.9.9",
		OnPhase: func(p string) { phases = append(phases, p) }}, f.deps())
	if err != nil {
		t.Fatal(err)
	}
	if r.Schema != report.ReportSchema || r.Version != "9.9.9" || r.CreatedAt != "2026-01-02T03:04:05Z" || !r.Deep {
		t.Fatalf("header %+v", r)
	}
	if !slices.Equal(phases, []string{"wifi", "network", "latency", "download", "upload"}) {
		t.Fatalf("phases %v", phases)
	}
	if f.radioDuring != "download" {
		t.Errorf("radio sampled during %q, want download", f.radioDuring)
	}
	if v, _ := r.Wifi.ChannelBusyPct.Get(); v != 20 || r.Wifi.RetryRatePct.Kind != measure.Unsupported {
		t.Errorf("radio %+v %+v", r.Wifi.ChannelBusyPct, r.Wifi.RetryRatePct)
	}
	if len(r.DNSBench) != len(DNSBenchServers) || r.DNSBench[0].Server != "system" || r.DNSBench[1].Provider != "Cloudflare" {
		t.Errorf("bench %+v", r.DNSBench)
	}
	if r.Speed == nil || r.Speed.Download != 200 {
		t.Errorf("speed %+v", r.Speed)
	}
	if len(r.Network.DNS) != 1 || r.Network.DNS[0].Provider != "Cloudflare" {
		t.Errorf("dns %+v", r.Network.DNS)
	}
	if atomic.LoadInt32(&f.maxInFlight) < 3 {
		t.Errorf("probes not concurrent (max %d in flight)", f.maxInFlight)
	}
	if len(r.Findings) != 0 {
		t.Errorf("findings on a healthy fake: %v", codes(r.Findings))
	}
}

func TestCollectShallow(t *testing.T) {
	f := &fake{gateway: "192.0.2.1"}
	r, err := CollectWith(context.Background(), Options{}, f.deps())
	if err != nil {
		t.Fatal(err)
	}
	if r.DNSBench != nil || r.Speed != nil || f.benchCalls != 0 || f.speedCalls != 0 {
		t.Fatalf("shallow run did deep work: %+v %+v", r.DNSBench, r.Speed)
	}
	if !r.Wifi.ChannelBusyPct.OK() {
		t.Error("radio not sampled at idle without speed test")
	}
	for _, c := range Capabilities(r) {
		if (c.Name == "dns_bench" || c.Name == "speed") && c.Kind != measure.Skipped {
			t.Errorf("%s: %s", c.Name, c.Kind)
		}
	}
}

func TestCollectNoGatewayAndWifiFailures(t *testing.T) {
	f := &fake{}
	r, _ := CollectWith(context.Background(), Options{}, f.deps())
	if r.Network.GatewayICMP.Kind != measure.Skipped || find(r.Findings, "no_gateway") == nil {
		t.Fatalf("no gateway: %+v %v", r.Network.GatewayICMP, codes(r.Findings))
	}
	if find(r.Findings, "gateway_unreachable") != nil {
		t.Fatal("skipped gateway probes must not conclude unreachable")
	}

	f = &fake{gateway: "192.0.2.1", wifiErr: errors.New("nmcli crashed")}
	r, err := CollectWith(context.Background(), Options{}, f.deps())
	if err != nil {
		t.Fatal(err)
	}
	if r.Wifi.SignalDBm.Kind != measure.Failed || r.Wifi.SignalDBm.Reason != "nmcli crashed" {
		t.Fatalf("wifi failure %+v", r.Wifi.SignalDBm)
	}
	if r.Wifi.ChannelBusyPct.Kind != measure.Failed {
		t.Error("radio sampled without an interface")
	}

	f = &fake{gateway: "192.0.2.1", notOnWifi: true}
	r, _ = CollectWith(context.Background(), Options{}, f.deps())
	if r.Wifi.SignalDBm.Kind != measure.Skipped || find(r.Findings, "signal_unknown") != nil {
		t.Fatalf("wired: %+v %v", r.Wifi.SignalDBm, codes(r.Findings))
	}
}

func TestCollectCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := &fake{gateway: "192.0.2.1"}
	if _, err := CollectWith(ctx, Options{Speed: true}, f.deps()); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
}

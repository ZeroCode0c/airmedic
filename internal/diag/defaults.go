//go:build !nocollect

package diag

import (
	"context"
	"runtime"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/dnsconf"
	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/netinfo"
	"github.com/ZeroCode0c/airmedic/internal/probe"
	"github.com/ZeroCode0c/airmedic/internal/report"
	"github.com/ZeroCode0c/airmedic/internal/speedtest"
	"github.com/ZeroCode0c/airmedic/internal/wifi"
)

// DefaultDeps are the real data sources of this machine.
func DefaultDeps() Deps {
	return Deps{
		Now:      time.Now,
		Platform: runtime.GOOS,
		Wifi: func(ctx context.Context) (report.Wifi, int, error) {
			info, err := wifi.Current(ctx)
			if err != nil {
				return report.Wifi{}, 0, err
			}
			return report.Wifi{
				SSID: info.SSID, Iface: info.Iface, Band: info.Band, Channel: info.Channel,
				Security: info.Security, BSSID: info.BSSID, Radio: info.Radio,
				SignalDBm: info.Signal, NoiseDBm: info.Noise, Neighbors: info.Neighbors,
				ChannelBusyPct: measure.NoneAs[float64](measure.Skipped, "not sampled"),
				RetryRatePct:   measure.NoneAs[float64](measure.Skipped, "not sampled"),
			}, info.FreqMHz, nil
		},
		ChannelBusy: wifi.ChannelBusy,
		RetryRate:   wifi.RetryRate,
		Congestion:  wifi.Congestion,
		LocalIP:     netinfo.LocalIP,
		Gateway:     netinfo.Gateway,
		ICMP:        probe.ICMP,
		TCP:         probe.TCP,
		GatewayTCP:  probe.GatewayTCP,
		DNSServers:  dnsconf.Servers,
		DescribeDNS: dnsconf.Describe,
		DNSBench:    probe.DNS,
		Speed: func(ctx context.Context, onPhase func(string)) (report.Speed, error) {
			return speedtest.Run(ctx, func(p speedtest.Phase) { onPhase(string(p)) })
		},
	}
}

// Collect runs a doctor diagnosis on this machine.
func Collect(ctx context.Context, opt Options) (report.Report, error) {
	return CollectWith(ctx, opt, DefaultDeps())
}

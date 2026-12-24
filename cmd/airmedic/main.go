// Command airmedic diagnoses, inspects, monitors and shares Wi-Fi.
package main

import (
	"context"
	"os"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/alerts"
	"github.com/ZeroCode0c/airmedic/internal/cli"
	"github.com/ZeroCode0c/airmedic/internal/diag"
	"github.com/ZeroCode0c/airmedic/internal/dnsconf"
	"github.com/ZeroCode0c/airmedic/internal/lan"
	"github.com/ZeroCode0c/airmedic/internal/monitor"
	"github.com/ZeroCode0c/airmedic/internal/netinfo"
	"github.com/ZeroCode0c/airmedic/internal/probe"
	"github.com/ZeroCode0c/airmedic/internal/report"
	"github.com/ZeroCode0c/airmedic/internal/server"
	"github.com/ZeroCode0c/airmedic/internal/speedtest"
	"github.com/ZeroCode0c/airmedic/internal/term"
	"github.com/ZeroCode0c/airmedic/internal/wifi"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
var version = "dev"

func main() {
	app := cli.NewApp(version, deps())
	os.Exit(cli.Execute(app, os.Args[1:]))
}

func monitorDeps() monitor.Deps {
	return monitor.Deps{
		GetBytes: func(ctx context.Context) (monitor.Bytes, error) {
			c, err := netinfo.ReadCounters(ctx)
			return monitor.Bytes{Rx: c.Rx, Tx: c.Tx}, err
		},
		Ping: func(ctx context.Context, host string) float64 {
			if l, ok := probe.ICMP(ctx, host, 1, 0).Get(); ok && l.Median >= 0 {
				return l.Median
			}
			return -1
		},
		Now: time.Now,
	}
}

func deps() cli.Deps {
	d := cli.Deps{
		WifiCurrent:  wifi.Current,
		WifiPassword: wifi.Password,
		WifiSecurity: wifi.Security,
		WifiSaved:    wifi.SavedNetworks,
		Copy:         term.Copy,
		Speed:        speedtest.Run,
		DNSServers:   dnsconf.Servers,
		DNSValidate:  dnsconf.Validate,
		DNSSet:       dnsconf.Set,
		DNSReset:     dnsconf.Reset,
		DNSDescribe:  dnsconf.Describe,
		Collect: func(ctx context.Context, o cli.DoctorOptions) (report.Report, error) {
			return diag.Collect(ctx, diag.Options{Deep: o.Deep, Speed: o.Speed, Version: version, OnPhase: o.OnPhase})
		},
		Watch: cli.RunWatch(monitorDeps()),
	}
	d.Monitor = cli.RunMonitor(cli.MonitorEnv{
		Monitor: monitorDeps(),
		Token: func() string {
			if t := os.Getenv("AIRMEDIC_TOKEN"); t != "" {
				return t
			}
			return server.NewToken()
		},
		Open: cli.OpenBrowser,
		Server: server.Deps{
			SavedNetworks: func(ctx context.Context) ([]server.Network, error) {
				nets, err := wifi.SavedNetworks(ctx)
				out := make([]server.Network, len(nets))
				for i, n := range nets {
					out[i] = server.Network{Name: n.Name, Security: n.Security}
				}
				return out, err
			},
			Password:    wifi.Password,
			Security:    wifi.Security,
			DNSServers:  dnsconf.Servers,
			ValidateDNS: dnsconf.Validate,
			SetDNS:      dnsconf.Set,
			ResetDNS:    dnsconf.Reset,
			DescribeDNS: dnsconf.Describe,
			Devices: func(ctx context.Context) ([]server.Device, error) {
				devs, err := lan.Scan(ctx)
				out := make([]server.Device, len(devs))
				for i, v := range devs {
					out[i] = server.Device{IP: v.IP, MAC: v.MAC, Hostname: v.Hostname, Type: v.Vendor}
				}
				return out, err
			},
			LocalIP:    netinfo.LocalIP,
			Gateway:    netinfo.Gateway,
			SaveAlerts: alerts.Save,
		},
	})
	return d
}

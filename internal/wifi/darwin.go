//go:build darwin

package wifi

import (
	"context"
	"strings"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/execx"
	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/parse"
)

const (
	toolTimeout = 10 * time.Second
	airportPath = "/System/Library/PrivateFrameworks/Apple80211.framework/Versions/Current/Resources/airport"
)

func macIface(ctx context.Context) string {
	if i := parse.MacWifiIface(execx.Run(ctx, toolTimeout, "networksetup", "-listallhardwareports")); i != "" {
		return i
	}
	return "en0"
}

func current(ctx context.Context) (Info, error) {
	start := time.Now()
	info := macCurrent(ctx)
	info.Signal = info.Signal.Timed(start, time.Since(start))
	info.Noise = info.Noise.Timed(start, time.Since(start))
	return info, nil
}

func macCurrent(ctx context.Context) Info {
	iface := macIface(ctx)
	info := Info{Iface: iface,
		Signal: measure.None[int]("not connected"),
		Noise:  measure.NoneAs[int](measure.Unsupported, "not reported")}

	// airport was removed in macOS 14.4; use it only where it still exists.
	if a := parse.ParseAirport(execx.Run(ctx, toolTimeout, airportPath, "-I")); a != nil {
		info.SSID, info.BSSID, info.Security, info.Radio, info.Channel = a.SSID, a.BSSID, a.Security, a.Radio, a.Channel
		info.Band = parse.BandOf(a.Channel, 0)
		if a.RSSI != nil {
			info.Signal = measure.Of(*a.RSSI, SrcAirport).Via("airport -I")
		}
		if a.Noise != nil {
			info.Noise = measure.Of(*a.Noise, SrcAirport).Via("airport -I")
		}
		return info
	}

	if sp := parse.ParseSystemProfiler(execx.Run(ctx, 20*time.Second, "system_profiler", "SPAirPortDataType", "-json"), iface); sp != nil {
		info.SSID, info.Security, info.Radio, info.Channel, info.Band = sp.SSID, sp.Security, sp.Radio, sp.Channel, sp.Band
		if sp.Signal != nil {
			info.Signal = measure.Of(*sp.Signal, SrcSysProfiler).Via("SPAirPortDataType")
		}
		if sp.Noise != nil {
			info.Noise = measure.Of(*sp.Noise, SrcSysProfiler).Via("SPAirPortDataType")
		}
		info.Neighbors = sp.Neighbors
	}
	if info.SSID == "" {
		info.SSID = parse.MacAirportNetwork(execx.Run(ctx, toolTimeout, "networksetup", "-getairportnetwork", iface))
	}
	if info.SSID == "" {
		info.SSID = parse.MacIpconfigSSID(execx.Run(ctx, toolTimeout, "ipconfig", "getsummary", iface))
	}
	// TODO(phase 4): CoreWLAN helper; SSIDs need Location permission since macOS 14.
	return info
}

func password(ctx context.Context, name string) (string, error) {
	// The keychain may show a dialog: give the user time to answer.
	out, err := execx.RunErr(ctx, 60*time.Second, "security", "find-generic-password", "-wa", name, "-D", "AirPort network password")
	if err == nil {
		return out, nil
	}
	if strings.Contains(err.Error(), "could not be found") {
		return "", nil
	}
	return "", ErrDenied
}

func security(context.Context, string) string { return "" }

func saved(ctx context.Context) ([]Saved, error) {
	out := []Saved{}
	for _, n := range parse.MacPreferredNetworks(execx.Run(ctx, toolTimeout, "networksetup", "-listpreferredwirelessnetworks", macIface(ctx))) {
		out = append(out, Saved{Name: n})
	}
	return out, nil
}

func channelBusy(context.Context, string, int) measure.M[float64] {
	return measure.NoneAs[float64](measure.Unsupported, "macOS does not expose channel busy time")
}

func retryRate(context.Context, string, time.Duration) measure.M[float64] {
	return measure.NoneAs[float64](measure.Unsupported, "macOS does not expose retry counters")
}

// Package wifi reads the Wi-Fi link: which network, how strong, how busy, and the
// saved profiles. Each value is a measure.M that says where it came from. On Linux
// structured APIs come first (NetworkManager over D-Bus, nl80211 over netlink) and
// text tools (nmcli, iw, /proc) only as a fallback; macOS and Windows still parse
// their tools' output (see docs/ARCHITECTURE.md for the plan).
package wifi

import (
	"context"
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/parse"
	"github.com/ZeroCode0c/airmedic/internal/report"
)

// Info is the current Wi-Fi link. A zero SSID means not connected.
type Info struct {
	SSID, Iface, Band, Security, BSSID, Radio string
	Channel                                   int
	FreqMHz                                   int
	Signal                                    measure.M[int]
	Noise                                     measure.M[int]
	Neighbors                                 []report.Neighbor // nil = cannot scan
}

// Saved is a saved Wi-Fi profile (never VPN or wired profiles).
type Saved struct{ Name, Security string }

// Errors are i18n keys.
var (
	ErrNotConnected = errors.New("common.not_connected")
	ErrDenied       = errors.New("pass.err.denied") // the OS refused to reveal the secret
)

// Source names.
const (
	SrcNM          = "networkmanager"
	SrcNL80211     = "nl80211"
	SrcNmcli       = "nmcli"
	SrcIw          = "iw"
	SrcProc        = "proc"
	SrcAirport     = "airport"
	SrcSysProfiler = "system_profiler"
	SrcNetsh       = "netsh"
)

// Current returns the active Wi-Fi link; not connected gives an Info with an
// empty SSID and a nil error.
func Current(ctx context.Context) (Info, error) { return current(ctx) }

// Password of a saved network (name or SSID; "" = the current one). "" with a
// nil error means open network or no secret stored; ErrDenied means the OS refused.
func Password(ctx context.Context, nameOrSSID string) (string, error) {
	if nameOrSSID == "" {
		info, err := current(ctx)
		if err != nil {
			return "", err
		}
		if info.SSID == "" {
			return "", ErrNotConnected
		}
		nameOrSSID = info.SSID
	}
	return password(ctx, nameOrSSID)
}

// Security of a saved network ("WPA2", "WPA3", "WEP", "" if open or unknown).
func Security(ctx context.Context, name string) string { return security(ctx, name) }

// SavedNetworks lists saved Wi-Fi profiles. (The contract's `Saved` function; the
// name is taken by the type.)
func SavedNetworks(ctx context.Context) ([]Saved, error) { return saved(ctx) }

// ChannelBusyWindow is how long ChannelBusy watches the channel counters.
const ChannelBusyWindow = time.Second

// ChannelBusy is the share of time the channel was busy (Linux survey data).
// freqMHz 0 means the channel in use.
func ChannelBusy(ctx context.Context, iface string, freqMHz int) measure.M[float64] {
	start := time.Now()
	return channelBusy(ctx, iface, freqMHz).Timed(start, time.Since(start))
}

// RetryRate is tx retries per transmitted frame (%) over `window` (Linux station counters).
func RetryRate(ctx context.Context, iface string, window time.Duration) measure.M[float64] {
	start := time.Now()
	return retryRate(ctx, iface, window).Timed(start, time.Since(start))
}

// Quality is a coarse signal grade.
type Quality string

const (
	Excellent Quality = "excellent"
	Good      Quality = "good"
	Fair      Quality = "fair"
	Weak      Quality = "weak"
	VeryWeak  Quality = "very_weak"
	Unknown   Quality = "unknown"
)

// QualityOf grades a signal. No value (or a non-negative one, which is a driver
// placeholder) is Unknown, never Excellent.
func QualityOf(dbm measure.M[int]) Quality {
	v, ok := dbm.Get()
	if !ok {
		return Unknown
	}
	return qualityOfDBm(v)
}

func qualityOfDBm(v int) Quality {
	switch {
	case v >= 0:
		return Unknown
	case v >= -50:
		return Excellent
	case v >= -60:
		return Good
	case v >= -70:
		return Fair
	case v >= -80:
		return Weak
	}
	return VeryWeak
}

// OverlapFactor is how much a neighbour `delta` channels away disturbs us
// (2.4 GHz channels overlap; 5/6 GHz ones only collide on the same channel).
func OverlapFactor(band string, delta int) float64 {
	if delta < 0 {
		delta = -delta
	}
	if band != "2.4" {
		if delta == 0 {
			return 1
		}
		return 0
	}
	switch {
	case delta == 0:
		return 1
	case delta <= 2:
		return 0.8
	case delta <= 4:
		return 0.4
	}
	return 0
}

// SignalWeight: a strong neighbour matters more than a faint one — 0 at -95 dBm,
// 1 from -60 dBm up, 0.5 when unknown.
func SignalWeight(dbm *int) float64 {
	if dbm == nil {
		return 0.5
	}
	return math.Min(1, math.Max(0, float64(*dbm+95)/35))
}

// Congestion scores interference from access points on (5/6 GHz) or overlapping
// (2.4 GHz) our channel, weighted by their signal. Density is only a proxy: seven
// idle routers can hurt less than one busy one, which is why Linux also measures
// channel busy time.
func Congestion(channel int, band string, n []report.Neighbor) report.Congestion {
	if channel <= 0 || n == nil {
		return report.Congestion{Level: "unknown"}
	}
	if band == "" {
		band = parse.BandOf(channel, 0)
	}
	count, w := 0, 0.0
	for _, nb := range n {
		if band == "2.4" && nb.Channel > 14 || band != "2.4" && nb.Channel <= 14 {
			continue
		}
		f := OverlapFactor(band, nb.Channel-channel)
		if f == 0 {
			continue
		}
		count++
		w += f * SignalWeight(nb.SignalDBm)
	}
	w = math.Round(w*100) / 100
	level := "high"
	switch {
	case w < 1.5: // one strong co-channel AP is common and usually harmless
		level = "low"
	case w < 3.5:
		level = "medium"
	}
	return report.Congestion{Level: level, Count: count, Weighted: &w}
}

// ── Pure helpers shared by the backends ─────────────────────────────

// busyFromSurveys turns two survey reads (b may be nil) into a measurement.
func busyFromSurveys(a, b *parse.Survey, source, method string, window time.Duration) measure.M[float64] {
	if a == nil {
		return measure.NoneAs[float64](measure.Unsupported, "the driver does not report channel busy time")
	}
	if b != nil {
		if d := parse.ChannelBusyDelta(*a, *b); d != nil {
			return measure.Of(*d, source).Via(method + " delta " + window.String())
		}
	}
	last := a
	if b != nil {
		last = b
	}
	if c := parse.ChannelBusyPct(*last); c != nil {
		return measure.Of(*c, source).Via(method + " cumulative since driver start")
	}
	return measure.NoneAs[float64](measure.Unsupported, "channel active time is zero")
}

// retryFromStations turns two station reads into a measurement.
func retryFromStations(a, b parse.Station, source, method string) measure.M[float64] {
	// Some drivers never count retries: a flat 0 with traffic is not a clean link.
	if a.TxRetries != nil && b.TxRetries != nil && *a.TxRetries == 0 && *b.TxRetries == 0 {
		return measure.NoneAs[float64](measure.Unsupported, "driver does not count retries")
	}
	if a.TxRetries == nil || b.TxRetries == nil {
		return measure.NoneAs[float64](measure.Unsupported, "driver does not count retries")
	}
	r := parse.RetryRatePct(a, b)
	if r == nil {
		return measure.None[float64]("too little traffic to measure retries")
	}
	return measure.Of(*r, source).Via(method)
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func intPtr(v int) *int { return &v }

func bitrate(bps int) string {
	if bps <= 0 {
		return ""
	}
	return strconv.FormatFloat(float64(bps)/1e6, 'f', 1, 64) + " MBit/s"
}

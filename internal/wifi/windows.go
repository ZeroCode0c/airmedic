//go:build windows

package wifi

import (
	"context"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/execx"
	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/parse"
)

const toolTimeout = 10 * time.Second

func current(ctx context.Context) (Info, error) {
	start := time.Now()
	out := execx.Run(ctx, toolTimeout, "netsh", "wlan", "show", "interfaces")
	info := winInfo(out, execx.Run(ctx, toolTimeout, "netsh", "wlan", "show", "networks", "mode=bssid"))
	info.Signal = info.Signal.Timed(start, time.Since(start))
	return info, nil
}

func password(ctx context.Context, name string) (string, error) {
	return netshPassword(execx.Run(ctx, toolTimeout, "netsh", "wlan", "show", "profile", "name="+name, "key=clear"))
}

func security(ctx context.Context, name string) string {
	return parse.NetshField(execx.Run(ctx, toolTimeout, "netsh", "wlan", "show", "profile", "name="+name), parse.NetshAuth...)
}

func saved(ctx context.Context) ([]Saved, error) {
	out := []Saved{}
	for _, n := range parse.NetshProfiles(execx.Run(ctx, toolTimeout, "netsh", "wlan", "show", "profiles")) {
		out = append(out, Saved{Name: n})
	}
	return out, nil
}

func channelBusy(context.Context, string, int) measure.M[float64] {
	return measure.NoneAs[float64](measure.Unsupported, "netsh does not expose channel busy time")
}

func retryRate(context.Context, string, time.Duration) measure.M[float64] {
	return measure.NoneAs[float64](measure.Unsupported, "netsh does not expose retry counters")
}

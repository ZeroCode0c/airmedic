// Package lan lists the devices in the local neighbour (ARP) table.
package lan

import (
	"context"
	"net/netip"
	"os"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/execx"
)

const toolTimeout = 10 * time.Second

// Scan returns one device per IP, sorted by address. Linux reads /proc/net/arp
// first (no tools); `ip neigh` and `arp -a` are fallbacks.
func Scan(ctx context.Context) ([]Device, error) {
	var d []Device
	switch runtime.GOOS {
	case "linux":
		if b, err := os.ReadFile("/proc/net/arp"); err == nil {
			d = ProcNetArp(string(b))
		}
		if len(d) == 0 {
			d = IPNeigh(execx.Run(ctx, toolTimeout, "ip", "-4", "neigh", "show"))
		}
		if len(d) == 0 {
			d = ArpUnix(execx.Run(ctx, toolTimeout, "arp", "-a"))
		}
	case "windows":
		d = ArpWindows(execx.Run(ctx, toolTimeout, "arp", "-a"))
		resolveNetBIOS(ctx, d)
	default:
		d = ArpUnix(execx.Run(ctx, toolTimeout, "arp", "-a"))
	}
	return Dedupe(d), nil
}

func resolveNetBIOS(ctx context.Context, d []Device) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i := range d[:min(32, len(d))] {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			d[i].Hostname = NbtstatName(execx.Run(ctx, 5*time.Second, "nbtstat", "-A", d[i].IP))
		}(i)
	}
	wg.Wait()
}

// Dedupe keeps the first entry per IP (a host can appear on two interfaces) and
// sorts numerically by address.
func Dedupe(d []Device) []Device {
	seen := map[string]bool{}
	out := make([]Device, 0, len(d))
	for _, x := range d {
		if !seen[x.IP] {
			seen[x.IP] = true
			out = append(out, x)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, ea := netip.ParseAddr(out[i].IP)
		b, eb := netip.ParseAddr(out[j].IP)
		if ea != nil || eb != nil {
			return out[i].IP < out[j].IP
		}
		return a.Less(b)
	})
	return out
}

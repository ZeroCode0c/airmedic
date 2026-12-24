// Package netinfo answers "which interface, address and router carry my traffic"
// and reads its byte counters.
package netinfo

import (
	"context"
	"net"
	"os"
	"runtime"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/execx"
)

// Counters are cumulative interface byte counters.
type Counters struct{ Rx, Tx uint64 }

const toolTimeout = 5 * time.Second

// DefaultInterface is the interface that carries the default route ("" when unknown).
func DefaultInterface(ctx context.Context) string {
	switch runtime.GOOS {
	case "linux":
		b, err := os.ReadFile("/proc/net/route")
		if err != nil {
			return ""
		}
		return ProcNetRoute(string(b))
	case "darwin":
		return sub(macIface, execx.Run(ctx, toolTimeout, "route", "-n", "get", "default"))
	}
	return ""
}

// LocalIP is the IPv4 address used to reach the internet (not docker/VPN when
// the routing table says otherwise).
func LocalIP(ctx context.Context) string {
	// The kernel picks the source address of a connected UDP socket without
	// sending anything: the most portable answer, no tools needed.
	if c, err := net.Dial("udp4", "1.1.1.1:53"); err == nil {
		ip := c.LocalAddr().(*net.UDPAddr).IP.String()
		c.Close()
		if ip != "" && ip != "0.0.0.0" {
			return ip
		}
	}
	switch runtime.GOOS {
	case "linux":
		if ip := sub(ipRouteSrc, execx.Run(ctx, toolTimeout, "ip", "-4", "route", "get", "1.1.1.1")); ip != "" {
			return ip
		}
	case "windows":
		if _, ip := WinDefaultRoute(execx.Run(ctx, toolTimeout, "route", "print", "-4", "0.0.0.0")); ip != "" {
			return ip
		}
	}
	if iface := DefaultInterface(ctx); iface != "" {
		if ip := ifaceIPv4(iface); ip != "" {
			return ip
		}
	}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 || i.Flags&net.FlagUp == 0 {
			continue
		}
		if ip := ifaceIPv4(i.Name); ip != "" {
			return ip
		}
	}
	return ""
}

func ifaceIPv4(name string) string {
	i, err := net.InterfaceByName(name)
	if err != nil {
		return ""
	}
	addrs, _ := i.Addrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			return n.IP.String()
		}
	}
	return ""
}

// Gateway is the IPv4 default router ("" when unknown).
func Gateway(ctx context.Context) string {
	switch runtime.GOOS {
	case "linux":
		if b, err := os.ReadFile("/proc/net/route"); err == nil {
			if gw := ProcNetRouteGateway(string(b)); gw != "" {
				return gw
			}
		}
		return sub(ipRouteVia, execx.Run(ctx, toolTimeout, "ip", "-4", "route", "show", "default"))
	case "darwin":
		return sub(macGateway, execx.Run(ctx, toolTimeout, "route", "-n", "get", "default"))
	case "windows":
		gw, _ := WinDefaultRoute(execx.Run(ctx, toolTimeout, "route", "print", "-4", "0.0.0.0"))
		return gw
	}
	return ""
}

// Counters returns the byte counters of the default-route interface. Summing
// every interface counts the same traffic twice (docker bridges, veth pairs, VPN
// tunnels on top of Wi-Fi), so virtual interfaces are never added.
func ReadCounters(ctx context.Context) (Counters, error) {
	switch runtime.GOOS {
	case "linux":
		b, err := os.ReadFile("/proc/net/dev")
		if err != nil {
			return Counters{}, err
		}
		return pickCounters(ProcNetDev(string(b)), DefaultInterface(ctx)), nil
	case "darwin":
		iface := DefaultInterface(ctx)
		if iface == "" {
			iface = "en0"
		}
		c, _ := NetstatMac(execx.Run(ctx, toolTimeout, "netstat", "-ibn", "-I", iface), iface)
		return c, nil
	case "windows":
		c, _ := NetstatWin(execx.Run(ctx, toolTimeout, "netstat", "-e"))
		return c, nil
	}
	return Counters{}, nil
}

func pickCounters(all map[string]Counters, iface string) Counters {
	if c, ok := all[iface]; ok && iface != "" && !IsVirtualInterface(iface) {
		return c
	}
	var sum Counters
	for name, c := range all {
		if IsVirtualInterface(name) {
			continue
		}
		sum.Rx += c.Rx
		sum.Tx += c.Tx
	}
	return sum
}

// Delta returns the bytes transferred between two readings. A counter that went
// backwards was reset (interface restarted, 32-bit wrap): that interval counts 0.
func Delta(prev, cur Counters) (rx, tx uint64) {
	if cur.Rx >= prev.Rx {
		rx = cur.Rx - prev.Rx
	}
	if cur.Tx >= prev.Tx {
		tx = cur.Tx - prev.Tx
	}
	return rx, tx
}

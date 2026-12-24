package netinfo

import (
	"regexp"
	"strconv"
	"strings"
)

// ProcNetRoute returns the interface holding the IPv4 default route with the
// lowest metric, from /proc/net/route ("" when none).
func ProcNetRoute(out string) string {
	best, bestMetric := "", int64(-1)
	lines := strings.Split(out, "\n")
	if len(lines) > 0 {
		lines = lines[1:]
	}
	for _, line := range lines {
		f := strings.Fields(line)
		if len(f) < 8 {
			continue
		}
		flags, err := strconv.ParseInt(f[3], 16, 64)
		if err != nil || flags&1 != 1 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		m, err := strconv.ParseInt(f[6], 10, 64)
		if err != nil {
			continue
		}
		if bestMetric < 0 || m < bestMetric {
			best, bestMetric = f[0], m
		}
	}
	return best
}

var devLine = regexp.MustCompile(`^\s*([^\s:]+):\s*(\d+)(?:\s+\d+){7}\s+(\d+)`)

// ProcNetDev returns byte counters from /proc/net/dev keyed by interface.
func ProcNetDev(out string) map[string]Counters {
	res := map[string]Counters{}
	for _, line := range strings.Split(out, "\n") {
		m := devLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		rx, _ := strconv.ParseUint(m[2], 10, 64)
		tx, _ := strconv.ParseUint(m[3], 10, 64)
		res[m[1]] = Counters{Rx: rx, Tx: tx}
	}
	return res
}

var virtual = regexp.MustCompile(`(?i)^(lo|docker\d*|br-|virbr|veth|vnet|tailscale|tun|tap|wg|zt|utun|vmnet|vboxnet|cni|flannel|cali|kube|podman|lxc|lxd)`)

// IsVirtualInterface reports interfaces whose traffic is already counted on a
// physical interface (bridges, veth pairs, VPN tunnels, loopback).
func IsVirtualInterface(name string) bool { return virtual.MatchString(name) }

var winRoute = regexp.MustCompile(`(?m)^\s*0\.0\.0\.0\s+0\.0\.0\.0\s+([\d.]+)\s+([\d.]+)\s+(\d+)`)

// WinDefaultRoute parses `route print -4 0.0.0.0`: gateway and interface IP of the
// default route with the lowest metric.
func WinDefaultRoute(out string) (gateway, ifaceIP string) {
	best := -1
	for _, m := range winRoute.FindAllStringSubmatch(out, -1) {
		metric, _ := strconv.Atoi(m[3])
		if best < 0 || metric < best {
			best, gateway, ifaceIP = metric, m[1], m[2]
		}
	}
	return gateway, ifaceIP
}

var (
	ipRouteSrc = regexp.MustCompile(`\bsrc\s+([\d.]+)`)
	ipRouteVia = regexp.MustCompile(`\bvia\s+([\d.]+)`)
	macGateway = regexp.MustCompile(`gateway:\s*([\d.]+)`)
	macIface   = regexp.MustCompile(`interface:\s*(\S+)`)
)

func sub(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

// NetstatWin parses `netstat -e` (the "Bytes" label is localized; it is the first
// row with exactly two numbers).
func NetstatWin(out string) (Counters, bool) {
	re := regexp.MustCompile(`^\S+\s+(\d+)\s+(\d+)\s*$`)
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		if m := re.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			rx, _ := strconv.ParseUint(m[1], 10, 64)
			tx, _ := strconv.ParseUint(m[2], 10, 64)
			return Counters{Rx: rx, Tx: tx}, true
		}
	}
	return Counters{}, false
}

// NetstatMac parses `netstat -ibn -I <iface>` (the <Link#n> row has the bytes).
func NetstatMac(out, iface string) (Counters, bool) {
	for _, line := range strings.Split(out, "\n") {
		p := strings.Fields(line)
		if len(p) >= 10 && p[0] == iface && strings.HasPrefix(p[2], "<Link") {
			rx, _ := strconv.ParseUint(p[6], 10, 64)
			tx, _ := strconv.ParseUint(p[9], 10, 64)
			return Counters{Rx: rx, Tx: tx}, true
		}
	}
	return Counters{}, false
}

// ProcNetRouteGateway returns the gateway (dotted IPv4) of the lowest-metric
// default route in /proc/net/route. The kernel writes it as little-endian hex.
func ProcNetRouteGateway(out string) string {
	iface := ProcNetRoute(out)
	if iface == "" {
		return ""
	}
	best := int64(-1)
	gw := ""
	for _, line := range strings.Split(out, "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 8 || f[0] != iface || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		m, _ := strconv.ParseInt(f[6], 10, 64)
		v, err := strconv.ParseUint(f[2], 16, 32)
		if err != nil || v == 0 {
			continue
		}
		if best < 0 || m < best {
			best = m
			gw = strconv.Itoa(int(v&0xff)) + "." + strconv.Itoa(int(v>>8&0xff)) + "." +
				strconv.Itoa(int(v>>16&0xff)) + "." + strconv.Itoa(int(v>>24&0xff))
		}
	}
	return gw
}

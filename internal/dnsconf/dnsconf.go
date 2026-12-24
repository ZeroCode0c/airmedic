// Package dnsconf reads and changes the DNS servers of the active connection.
package dnsconf

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/execx"
	"github.com/ZeroCode0c/airmedic/internal/netinfo"
)

// Error codes are i18n keys.
var (
	ErrMissing      = errors.New("dns.err.missing")
	ErrInvalid      = errors.New("dns.err.invalid")
	ErrNoConnection = errors.New("dns.err.no_connection")
)

const toolTimeout = 15 * time.Second

var stubs = map[string]bool{"127.0.0.53": true, "127.0.0.54": true, "::1": true}

// Servers returns the DNS servers in use. On Linux a systemd-resolved stub is
// replaced by the real upstream servers.
func Servers(ctx context.Context) []string {
	switch runtime.GOOS {
	case "windows":
		return windowsServers(ctx)
	case "darwin":
		svc := macWifiService(ctx)
		var manual []string
		for _, l := range strings.Split(execx.Run(ctx, toolTimeout, "networksetup", "-getdnsservers", svc), "\n") {
			if l = strings.TrimSpace(l); IsIP(l) {
				manual = append(manual, l)
			}
		}
		if len(manual) > 0 {
			return manual
		}
		return Scutil(execx.Run(ctx, toolTimeout, "scutil", "--dns"))
	}
	var servers []string
	if b, err := os.ReadFile("/etc/resolv.conf"); err == nil {
		servers = ResolvConf(string(b))
	}
	if !onlyStubs(servers) {
		return servers
	}
	// systemd-resolved writes its real upstream list here: no tool needed.
	if b, err := os.ReadFile("/run/systemd/resolve/resolv.conf"); err == nil {
		if real := filterIP(ResolvConf(string(b))); len(real) > 0 && !onlyStubs(real) {
			return real
		}
	}
	if real := filterIP(ResolvectlDNS(execx.Run(ctx, toolTimeout, "resolvectl", "dns"))); len(real) > 0 {
		return real
	}
	return servers
}

func onlyStubs(s []string) bool {
	for _, x := range s {
		if !stubs[x] {
			return false
		}
	}
	return true // also for an empty list
}

func filterIP(s []string) []string {
	var out []string
	for _, x := range s {
		if IsIP(x) {
			out = append(out, x)
		}
	}
	return out
}

func windowsServers(ctx context.Context) []string {
	out := execx.Run(ctx, toolTimeout, "powershell", "-NoProfile", "-NonInteractive", "-Command",
		"Get-DnsClientServerAddress -AddressFamily IPv4,IPv6 | Where-Object { $_.ServerAddresses } | ForEach-Object { $_.ServerAddresses }")
	var list []string
	for _, l := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		l = strings.TrimSpace(l)
		if IsIP(l) && !strings.HasPrefix(l, "fec0:") {
			list = appendUnique(list, l)
		}
	}
	if len(list) > 0 {
		return list
	}
	return IpconfigAll(execx.Run(ctx, toolTimeout, "ipconfig", "/all"))
}

// Validate returns the non-empty servers trimmed, or ErrMissing / ErrInvalid.
func Validate(primary, secondary string) ([]string, error) {
	var list []string
	for _, v := range []string{primary, secondary} {
		if v = strings.TrimSpace(v); v != "" {
			list = append(list, v)
		}
	}
	if len(list) == 0 {
		return nil, ErrMissing
	}
	for _, v := range list {
		if !IsIP(v) {
			return nil, ErrInvalid
		}
	}
	return list, nil
}

func split(servers []string) (v4, v6 []netip.Addr) {
	for _, s := range servers {
		a, err := netip.ParseAddr(s)
		if err != nil {
			continue
		}
		if a.Is4() || a.Is4In6() {
			v4 = append(v4, a.Unmap())
		} else {
			v6 = append(v6, a)
		}
	}
	return v4, v6
}

// Set makes servers the static DNS of the active connection.
func Set(ctx context.Context, servers []string) error {
	for _, s := range servers {
		if !IsIP(s) {
			return ErrInvalid
		}
	}
	if len(servers) == 0 {
		return ErrMissing
	}
	switch runtime.GOOS {
	case "windows":
		return winSet(ctx, servers)
	case "darwin":
		_, err := execx.RunErr(ctx, toolTimeout, "networksetup", append([]string{"-setdnsservers", macWifiService(ctx)}, servers...)...)
		return err
	}
	v4, v6 := split(servers)
	if err := nmSetDNS(ctx, netinfo.DefaultInterface(ctx), v4, v6, true); err == nil || !errors.Is(err, errFallback) {
		return err
	}
	return nmcliSet(ctx, servers)
}

// Reset goes back to the servers handed out by DHCP / the router.
func Reset(ctx context.Context) error {
	switch runtime.GOOS {
	case "windows":
		name := winInterface(ctx)
		if _, err := execx.RunErr(ctx, toolTimeout, "netsh", "interface", "ip", "set", "dns", "name="+name, "source=dhcp"); err != nil {
			return err
		}
		execx.Run(ctx, toolTimeout, "netsh", "interface", "ipv6", "set", "dns", "name="+name, "source=dhcp")
		return nil
	case "darwin":
		_, err := execx.RunErr(ctx, toolTimeout, "networksetup", "-setdnsservers", macWifiService(ctx), "Empty")
		return err
	}
	if err := nmSetDNS(ctx, netinfo.DefaultInterface(ctx), nil, nil, false); err == nil || !errors.Is(err, errFallback) {
		return err
	}
	return nmcliReset(ctx)
}

// ── nmcli fallback ─────────────────────────────────────────────────

// splitNmcli splits a terse nmcli line on unescaped ':'.
func splitNmcli(line string) []string {
	var fields []string
	var cur strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line):
			i++
			cur.WriteByte(line[i])
		case line[i] == ':':
			fields = append(fields, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(line[i])
		}
	}
	return append(fields, cur.String())
}

func nmcliConnection(ctx context.Context) (string, error) {
	if iface := netinfo.DefaultInterface(ctx); iface != "" {
		out := execx.Run(ctx, toolTimeout, "nmcli", "-g", "GENERAL.CONNECTION", "device", "show", iface)
		if name := strings.Join(splitNmcli(out), ":"); name != "" {
			return name, nil
		}
	}
	out := execx.Run(ctx, toolTimeout, "nmcli", "-t", "-f", "NAME,TYPE", "connection", "show", "--active")
	for _, l := range strings.Split(out, "\n") {
		f := splitNmcli(l)
		if len(f) >= 2 && (f[1] == "802-11-wireless" || f[1] == "802-3-ethernet") {
			return f[0], nil
		}
	}
	return "", ErrNoConnection
}

// NmcliSetArgs builds the `nmcli connection modify` arguments.
func NmcliSetArgs(conn string, servers []string) []string {
	v4, v6 := split(servers)
	args := []string{"connection", "modify", "id", conn}
	if len(v4) > 0 {
		args = append(args, "ipv4.dns", join(v4), "ipv4.ignore-auto-dns", "yes")
	}
	if len(v6) > 0 {
		args = append(args, "ipv6.dns", join(v6), "ipv6.ignore-auto-dns", "yes")
	}
	return args
}

func join(a []netip.Addr) string {
	s := make([]string, len(a))
	for i, x := range a {
		s[i] = x.String()
	}
	return strings.Join(s, " ")
}

func nmcliSet(ctx context.Context, servers []string) error {
	conn, err := nmcliConnection(ctx)
	if err != nil {
		return err
	}
	if _, err := execx.RunErr(ctx, toolTimeout, "nmcli", NmcliSetArgs(conn, servers)...); err != nil {
		return err
	}
	_, err = execx.RunErr(ctx, 30*time.Second, "nmcli", "connection", "up", "id", conn)
	return err
}

func nmcliReset(ctx context.Context) error {
	conn, err := nmcliConnection(ctx)
	if err != nil {
		return err
	}
	if _, err := execx.RunErr(ctx, toolTimeout, "nmcli", "connection", "modify", "id", conn,
		"ipv4.dns", "", "ipv4.ignore-auto-dns", "no", "ipv6.dns", "", "ipv6.ignore-auto-dns", "no"); err != nil {
		return err
	}
	_, err = execx.RunErr(ctx, 30*time.Second, "nmcli", "connection", "up", "id", conn)
	return err
}

// ── macOS / Windows ────────────────────────────────────────────────

func macWifiService(ctx context.Context) string {
	if m := macWifiPort.FindStringSubmatch(execx.Run(ctx, toolTimeout, "networksetup", "-listallhardwareports")); m != nil {
		return strings.TrimSpace(m[1])
	}
	return "Wi-Fi"
}

func winInterface(ctx context.Context) string {
	if m := winIfaceName.FindStringSubmatch(execx.Run(ctx, toolTimeout, "netsh", "wlan", "show", "interfaces")); m != nil {
		if n := strings.TrimSpace(m[1]); n != "" {
			return n
		}
	}
	return "Wi-Fi"
}

func winSet(ctx context.Context, servers []string) error {
	name := winInterface(ctx)
	v4, v6 := split(servers)
	for _, fam := range []struct {
		name string
		list []netip.Addr
	}{{"ip", v4}, {"ipv6", v6}} {
		for i, a := range fam.list {
			var args []string
			if i == 0 {
				args = []string{"interface", fam.name, "set", "dns", "name=" + name, "static", a.String(), "primary"}
			} else {
				args = []string{"interface", fam.name, "add", "dns", "name=" + name, a.String(), "index=" + itoa(i+1)}
			}
			if _, err := execx.RunErr(ctx, toolTimeout, "netsh", args...); err != nil {
				return err
			}
		}
	}
	return nil
}

func itoa(i int) string { return strconv.Itoa(i) }

// Describe names well-known public resolvers ("" when unknown).
func Describe(server string) string { return known[server] }

var known = map[string]string{
	"1.1.1.1":              "Cloudflare",
	"1.0.0.1":              "Cloudflare (secondary)",
	"2606:4700:4700::1111": "Cloudflare",
	"2606:4700:4700::1001": "Cloudflare (secondary)",
	"8.8.8.8":              "Google",
	"8.8.4.4":              "Google (secondary)",
	"2001:4860:4860::8888": "Google",
	"2001:4860:4860::8844": "Google (secondary)",
	"9.9.9.9":              "Quad9",
	"149.112.112.112":      "Quad9 (secondary)",
	"208.67.222.222":       "OpenDNS",
	"208.67.220.220":       "OpenDNS (secondary)",
	"94.140.14.14":         "AdGuard",
	"94.140.15.15":         "AdGuard (secondary)",
	"100.100.100.100":      "Tailscale MagicDNS",
	"fd7a:115c:a1e0::53":   "Tailscale MagicDNS",
}

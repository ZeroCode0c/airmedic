package dnsconf

import (
	"net/netip"
	"regexp"
	"strings"
)

var nameserver = regexp.MustCompile(`(?m)^\s*nameserver\s+(\S+)`)

// ResolvConf returns nameservers (IPv4 and IPv6, zone stripped) without duplicates.
func ResolvConf(out string) []string {
	var servers []string
	for _, m := range nameserver.FindAllStringSubmatch(out, -1) {
		servers = appendUnique(servers, stripZone(m[1]))
	}
	return servers
}

// ResolvectlDNS parses `resolvectl dns` (`Link 3 (wlan0): 1.1.1.1 8.8.8.8#dns.google`).
func ResolvectlDNS(out string) []string {
	var servers []string
	for _, line := range strings.Split(out, "\n") {
		rest := ""
		if i := strings.Index(line, "):"); i >= 0 {
			rest = line[i+2:]
		} else if strings.HasPrefix(line, "Global:") {
			rest = line[len("Global:"):]
		}
		for _, s := range strings.Fields(rest) {
			if i := strings.IndexByte(s, '#'); i >= 0 {
				s = s[:i]
			}
			if s = stripZone(s); s != "" {
				servers = appendUnique(servers, s)
			}
		}
	}
	return servers
}

func stripZone(s string) string {
	if i := strings.IndexByte(s, '%'); i >= 0 {
		return s[:i]
	}
	return s
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

// IsIP accepts plain IPv4/IPv6 literals (no zones, no ports, no leading zeros).
func IsIP(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.Zone() == ""
}

var (
	scutilNS     = regexp.MustCompile(`nameserver\[\d+\]\s*:\s*(\S+)`)
	macWifiPort  = regexp.MustCompile(`Hardware Port:\s*((?:Wi-Fi|AirPort)[^\n]*)`)
	winIfaceName = regexp.MustCompile(`(?mi)^\s*(?:Name|Nombre|Nom)\s*:\s*(.+)$`)
	ipv4Any      = regexp.MustCompile(`(\d{1,3}(?:\.\d{1,3}){3})`)
	ipconfigDNS  = regexp.MustCompile(`:\s*[\d.]+\s*$`)
	ipconfigCont = regexp.MustCompile(`^\s+[\d.]+\s*$`)
)

// Scutil parses `scutil --dns`.
func Scutil(out string) []string {
	var s []string
	for _, m := range scutilNS.FindAllStringSubmatch(out, -1) {
		s = appendUnique(s, m[1])
	}
	return s
}

// IpconfigAll extracts DNS servers from `ipconfig /all` in any language: lines
// mentioning DNS that end in an address, plus their continuation lines.
func IpconfigAll(out string) []string {
	lines := strings.Split(strings.ReplaceAll(out, "\r", ""), "\n")
	var dns []string
	for i := 0; i < len(lines); i++ {
		if !strings.Contains(strings.ToUpper(lines[i]), "DNS") || !ipconfigDNS.MatchString(lines[i]) {
			continue
		}
		parts := strings.Split(lines[i], ":")
		if v := strings.TrimSpace(parts[len(parts)-1]); ipv4Any.MatchString(v) && IsIP(v) {
			dns = appendUnique(dns, v)
		}
		for j := i + 1; j < len(lines) && ipconfigCont.MatchString(lines[j]); j++ {
			if v := strings.TrimSpace(lines[j]); IsIP(v) {
				dns = appendUnique(dns, v)
			}
		}
	}
	return dns
}

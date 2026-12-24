package lan

import (
	"regexp"
	"strconv"
	"strings"
)

// Device is a host seen in the neighbour (ARP) table.
type Device struct {
	IP       string `json:"ip"`
	MAC      string `json:"mac"`
	Hostname string `json:"hostname"`
	Vendor   string `json:"type"` // "type" on the wire, as the dashboard expects
}

// usableMAC rejects broadcast, all-zero and multicast addresses (not devices).
func usableMAC(mac string) bool {
	m := strings.ToLower(strings.ReplaceAll(mac, "-", ":"))
	if m == "ff:ff:ff:ff:ff:ff" || m == "00:00:00:00:00:00" || len(m) < 2 {
		return false
	}
	b, err := strconv.ParseUint(m[:2], 16, 8)
	return err == nil && b&1 == 0
}

var (
	ipNeighLine = regexp.MustCompile(`(?i)^(\d{1,3}(?:\.\d{1,3}){3})\s+dev\s+\S+.*?\blladdr\s+([\da-f:]{17})\s+(\S+)`)
	arpUnixLine = regexp.MustCompile(`(?i)^(\S+)\s+\(([\d.]+)\)\s+at\s+([\da-f:]+)`)
	arpWinLine  = regexp.MustCompile(`(?i)^\s*([\d.]+)\s+([\da-f]{2}(?:-[\da-f]{2}){5})\s+\S+`)
	nbtName     = regexp.MustCompile(`(?m)^\s*(\S+)\s+<00>\s+UNIQUE`)
)

func device(ip, mac, host string) Device {
	mac = strings.ToLower(mac)
	return Device{IP: ip, MAC: mac, Hostname: host, Vendor: GuessVendor(mac)}
}

// IPNeigh parses `ip neigh show` (Linux), skipping FAILED and multicast entries.
func IPNeigh(out string) []Device {
	var d []Device
	for _, l := range strings.Split(out, "\n") {
		if m := ipNeighLine.FindStringSubmatch(l); m != nil && m[3] != "FAILED" && usableMAC(m[2]) {
			d = append(d, device(m[1], m[2], ""))
		}
	}
	return d
}

// ProcNetArp parses /proc/net/arp (Linux, no tools): flags 0x0 = incomplete.
func ProcNetArp(out string) []Device {
	var d []Device
	lines := strings.Split(out, "\n")
	for _, l := range lines[min(1, len(lines)):] {
		f := strings.Fields(l)
		if len(f) < 6 {
			continue
		}
		flags, err := strconv.ParseUint(strings.TrimPrefix(f[2], "0x"), 16, 32)
		if err != nil || flags&0x2 == 0 || !usableMAC(f[3]) {
			continue
		}
		d = append(d, device(f[0], f[3], ""))
	}
	return d
}

// ArpUnix parses `arp -a` on macOS/BSD/Linux: `host (1.2.3.4) at aa:bb:… on en0`.
// macOS drops leading zeros (a:b:c…): they are restored.
func ArpUnix(out string) []Device {
	var d []Device
	for _, l := range strings.Split(out, "\n") {
		m := arpUnixLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		parts := strings.Split(m[3], ":")
		for i, p := range parts {
			if len(p) == 1 {
				parts[i] = "0" + p
			}
		}
		mac := strings.ToLower(strings.Join(parts, ":"))
		if len(mac) != 17 || !usableMAC(mac) {
			continue
		}
		host := m[1]
		if host == "?" {
			host = ""
		}
		d = append(d, device(m[2], mac, host))
	}
	return d
}

// ArpWindows parses `arp -a` on Windows: `  192.168.1.1   aa-bb-cc-dd-ee-ff   dynamic`.
func ArpWindows(out string) []Device {
	var d []Device
	for _, l := range strings.Split(out, "\n") {
		if m := arpWinLine.FindStringSubmatch(strings.TrimRight(l, "\r")); m != nil && usableMAC(m[2]) {
			d = append(d, device(m[1], strings.ReplaceAll(m[2], "-", ":"), ""))
		}
	}
	return d
}

// NbtstatName extracts the NetBIOS name from `nbtstat -A <ip>` ("" when none).
func NbtstatName(out string) string {
	if m := nbtName.FindStringSubmatch(out); m != nil {
		return strings.ToLower(m[1])
	}
	return ""
}

var oui = map[string]string{
	"A4C3F0": "Apple", "A860B6": "Apple", "3C22FB": "Apple",
	"DC56E7": "Apple", "F0D1A9": "Apple", "6C96CF": "Apple",
	"B868A3": "Samsung", "A890CE": "Samsung", "84119E": "Samsung",
	"E8610D": "Google", "F4F5D8": "Google", "54609A": "Google",
	"5C8D4E": "Amazon", "FC65DE": "Amazon", "A002DC": "Amazon",
	"B0A737": "Roku", "88DE7C": "TP-Link", "E894F6": "TP-Link",
	"44D9E7": "Ubiquiti", "802AA8": "Ubiquiti",
	"001A2B": "Cisco", "00264A": "Cisco",
	"B827EB": "Raspberry Pi", "DCA632": "Raspberry Pi", "E45F01": "Raspberry Pi",
}

// GuessVendor names a few common OUI prefixes; locally administered MACs are
// randomised by the device ("Private (random MAC)").
func GuessVendor(mac string) string {
	hex := strings.ToUpper(strings.NewReplacer(":", "", "-", "").Replace(mac))
	if len(hex) < 6 {
		return "Unknown"
	}
	if b, err := strconv.ParseUint(hex[:2], 16, 8); err == nil && b&2 == 2 {
		return "Private (random MAC)"
	}
	if v, ok := oui[hex[:6]]; ok {
		return v
	}
	return "Unknown"
}

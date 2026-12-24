package parse

import "strings"

// SplitNmcli splits one line of `nmcli -t` output. nmcli escapes ':' and '\'
// inside a field with a backslash (BSSIDs and SSIDs contain colons), so a plain
// strings.Split breaks them apart.
func SplitNmcli(line string) []string {
	var fields []string
	var cur strings.Builder
	r := []rune(line)
	for i := 0; i < len(r); i++ {
		switch {
		case r[i] == '\\' && i+1 < len(r):
			i++
			cur.WriteRune(r[i])
		case r[i] == ':':
			fields = append(fields, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r[i])
		}
	}
	return append(fields, cur.String())
}

// NmcliValue joins a `nmcli -g` value back together (it is escaped like -t).
func NmcliValue(out string) string { return strings.Join(SplitNmcli(strings.TrimSpace(out)), ":") }

// ScanEntry is one access point from `nmcli dev wifi list`.
type ScanEntry struct {
	InUse     bool
	SSID      string
	SignalPct *int
	Channel   *int
	FreqMHz   *int
	Security  string
	BSSID     string
}

// NmcliWifiList parses `nmcli -t -f IN-USE,SSID,SIGNAL,CHAN,FREQ,SECURITY,BSSID dev wifi list`.
func NmcliWifiList(out string) []ScanEntry {
	var entries []ScanEntry
	for _, line := range lines(out) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := SplitNmcli(line)
		if len(f) < 7 {
			continue
		}
		sec := f[5]
		if sec == "--" {
			sec = ""
		}
		entries = append(entries, ScanEntry{
			InUse:     strings.TrimSpace(f[0]) == "*",
			SSID:      f[1],
			SignalPct: atoi(f[2]),
			Channel:   atoi(f[3]),
			FreqMHz:   atoi(strings.TrimSuffix(strings.TrimSpace(f[4]), " MHz")),
			Security:  sec,
			BSSID:     f[6],
		})
	}
	return entries
}

// NmcliDevice is one row of `nmcli -t -f DEVICE,TYPE,STATE,CONNECTION device`.
type NmcliDevice struct{ Device, Type, State, Connection string }

func NmcliDevices(out string) []NmcliDevice {
	var d []NmcliDevice
	for _, line := range lines(out) {
		f := SplitNmcli(line)
		if len(f) < 3 {
			continue
		}
		dev := NmcliDevice{Device: f[0], Type: f[1], State: f[2]}
		if len(f) > 3 {
			dev.Connection = f[3]
		}
		d = append(d, dev)
	}
	return d
}

// NmcliWifiConnections returns the names of Wi-Fi profiles in
// `nmcli -t -f NAME,TYPE connection show` (VPNs, ethernet… are skipped).
func NmcliWifiConnections(out string) []string {
	var names []string
	for _, line := range lines(out) {
		f := SplitNmcli(line)
		if len(f) >= 2 && f[1] == "802-11-wireless" {
			names = append(names, f[0])
		}
	}
	return names
}

// NMQualityToDBm inverts NetworkManager's 0–100 "SIGNAL", a linear scale
// between -100 dBm (0 %) and -40 dBm (100 %).
func NMQualityToDBm(pct int) int {
	p := min(100, max(0, pct))
	v := -40 - float64(100-p)*60/100
	return int(roundHalfUp(v))
}

// KeyMgmtSecurity maps 802-11-wireless-security.key-mgmt to a label.
func KeyMgmtSecurity(km string) string {
	switch {
	case km == "":
		return ""
	case km == "none":
		return "WEP"
	case km == "sae":
		return "WPA3"
	case strings.HasPrefix(km, "wpa"):
		return "WPA2"
	}
	return km
}

// roundHalfUp matches JavaScript's Math.round (half toward +∞).
func roundHalfUp(v float64) float64 {
	f := float64(int64(v))
	if v < 0 && f != v {
		f-- // floor
	}
	if v-f >= 0.5 {
		return f + 1
	}
	return f
}

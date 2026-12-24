package parse

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/ZeroCode0c/airmedic/internal/report"
)

// Airport is `airport -I` (removed in macOS 14.4; used only where it still exists).
type Airport struct {
	SSID, BSSID, Security, Radio string
	RSSI, Noise                  *int
	Channel                      int
}

func airportGet(out, key string) string {
	m := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(key) + `:\s*(.+?)\s*$`).FindStringSubmatch(out)
	if m == nil {
		return ""
	}
	return m[1]
}

// ParseAirport returns nil if the output has no SSID line.
func ParseAirport(out string) *Airport {
	if !regexp.MustCompile(`(?m)^\s*SSID:`).MatchString(out) {
		return nil
	}
	a := &Airport{
		SSID:     airportGet(out, "SSID"),
		BSSID:    airportGet(out, "BSSID"),
		Security: airportGet(out, "link auth"),
	}
	if r := atoi(airportGet(out, "agrCtlRSSI")); r != nil && *r < 0 {
		a.RSSI = r
	}
	if n := atoi(airportGet(out, "agrCtlNoise")); n != nil && *n < 0 {
		a.Noise = n
	}
	if ch := regexp.MustCompile(`^(\d+)`).FindStringSubmatch(airportGet(out, "channel")); ch != nil {
		a.Channel, _ = strconv.Atoi(ch[1])
	}
	if rate := airportGet(out, "lastTxRate"); rate != "" {
		a.Radio = rate + " Mbps"
	}
	return a
}

// SystemProfiler is the current network of `system_profiler SPAirPortDataType -json`.
type SystemProfiler struct {
	SSID, Security, Radio, Band string
	Signal, Noise               *int
	Channel                     int
	Neighbors                   []report.Neighbor // nil when the section is missing
}

type spNet map[string]any

func (n spNet) str(k string) string {
	switch v := n[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

var (
	reSpSig  = regexp.MustCompile(`(-\d+)\s*dBm\s*/\s*(-\d+)\s*dBm`)
	reSpCh   = regexp.MustCompile(`^(\d+)`)
	reSpBand = regexp.MustCompile(`(2|5|6)\s*GHz`)
)

func spSignal(s string) (sig, noise *int) {
	if m := reSpSig.FindStringSubmatch(s); m != nil {
		return atoi(m[1]), atoi(m[2])
	}
	if m := reDBm.FindStringSubmatch(s); m != nil {
		return atoi(m[1]), nil
	}
	return nil, nil
}

// ParseSystemProfiler picks the interface named iface (or the first one).
// SSIDs redacted by macOS without Location permission come back empty.
func ParseSystemProfiler(out, iface string) *SystemProfiler {
	var data struct {
		SP []struct {
			Ifaces []spNet `json:"spairport_airport_interfaces"`
		} `json:"SPAirPortDataType"`
	}
	if json.Unmarshal([]byte(out), &data) != nil || len(data.SP) == 0 || len(data.SP[0].Ifaces) == 0 {
		return nil
	}
	ifs := data.SP[0].Ifaces
	cur := ifs[0]
	for _, i := range ifs {
		if i.str("_name") == iface {
			cur = i
			break
		}
	}
	res := &SystemProfiler{}
	if raw, ok := cur["spairport_current_network_information"].(map[string]any); ok {
		net := spNet(raw)
		if name := net.str("_name"); name != "<redacted>" {
			res.SSID = name
		}
		res.Signal, res.Noise = spSignal(net.str("spairport_signal_noise"))
		chs := net.str("spairport_network_channel")
		if m := reSpCh.FindStringSubmatch(chs); m != nil {
			res.Channel, _ = strconv.Atoi(m[1])
		}
		if m := reSpBand.FindStringSubmatch(chs); m != nil {
			res.Band = map[string]string{"2": "2.4", "5": "5", "6": "6"}[m[1]]
		} else {
			res.Band = BandOf(res.Channel, 0)
		}
		res.Security = strings.ToUpper(strings.ReplaceAll(
			strings.TrimPrefix(net.str("spairport_security_mode"), "spairport_security_mode_"), "_", " "))
		res.Radio = net.str("spairport_network_phymode")
	}
	if others, ok := cur["spairport_airport_other_local_wireless_networks"].([]any); ok {
		res.Neighbors = []report.Neighbor{}
		for _, o := range others {
			m, ok := o.(map[string]any)
			if !ok {
				continue
			}
			n := spNet(m)
			ch := reSpCh.FindStringSubmatch(n.str("spairport_network_channel"))
			if ch == nil {
				continue
			}
			c, _ := strconv.Atoi(ch[1])
			sig, _ := spSignal(n.str("spairport_signal_noise"))
			res.Neighbors = append(res.Neighbors, report.Neighbor{Channel: c, SignalDBm: sig})
		}
	}
	return res
}

// MacWifiIface finds the Wi-Fi device in `networksetup -listallhardwareports`.
func MacWifiIface(out string) string {
	m := regexp.MustCompile(`Hardware Port:\s*(?:Wi-Fi|AirPort)\s*\n\s*Device:\s*(\S+)`).FindStringSubmatch(out)
	if m == nil {
		return ""
	}
	return m[1]
}

// MacAirportNetwork reads `networksetup -getairportnetwork <iface>`.
func MacAirportNetwork(out string) string {
	m := regexp.MustCompile(`Current Wi-Fi Network:\s*(.+)`).FindStringSubmatch(out)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// MacIpconfigSSID reads `ipconfig getsummary <iface>` (redacted → "").
func MacIpconfigSSID(out string) string {
	m := regexp.MustCompile(`(?m)^\s*SSID\s*:\s*(.+?)\s*$`).FindStringSubmatch(out)
	if m == nil || m[1] == "<redacted>" {
		return ""
	}
	return m[1]
}

// MacPreferredNetworks reads `networksetup -listpreferredwirelessnetworks <iface>`.
func MacPreferredNetworks(out string) []string {
	var names []string
	ls := lines(out)
	if len(ls) > 0 {
		ls = ls[1:] // "Preferred networks on en0:"
	}
	for _, l := range ls {
		if l = strings.TrimSpace(l); l != "" {
			names = append(names, l)
		}
	}
	return names
}

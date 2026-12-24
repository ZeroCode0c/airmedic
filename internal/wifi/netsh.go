package wifi

// Windows netsh parsing lives here, without a build tag, so it is tested on every OS.

import (
	"strconv"
	"strings"

	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/parse"
)

// winInfo assembles Info from netsh output (field names vary with the language).
func winInfo(out, scan string) Info {
	f := func(names []string) string { return parse.NetshField(out, names...) }
	info := Info{
		Iface:    f(parse.NetshName),
		SSID:     f(parse.NetshSSID),
		BSSID:    f(parse.NetshBSSID),
		Security: f(parse.NetshAuth),
		Radio:    f(parse.NetshRadio),
		Signal:   measure.None[int]("not connected"),
		Noise:    measure.NoneAs[int](measure.Unsupported, "netsh does not report noise"),
	}
	info.Channel, _ = strconv.Atoi(f(parse.NetshChannel))
	info.Band = parse.NetshBandOf(f(parse.NetshBand))
	if info.Band == "" {
		info.Band = parse.BandOf(info.Channel, 0)
	}
	if pct, err := strconv.Atoi(strings.TrimSuffix(f(parse.NetshSignal), "%")); err == nil && info.SSID != "" {
		info.Signal = measure.Est(parse.PercentToDBm(pct), SrcNetsh, "Windows signal % mapped to dBm").Via("wlan show interfaces")
	}
	if scan != "" {
		n := parse.NetshNeighbors(scan)
		// The connected AP is in the scan too: drop one entry on our channel.
		for i := range n {
			if info.Channel > 0 && n[i].Channel == info.Channel {
				n = append(n[:i], n[i+1:]...)
				break
			}
		}
		info.Neighbors = n
	}
	return info
}

var (
	netshSecKey     = []string{"Security key", "Clave de seguridad", "Clé de sécurité", "Sicherheitsschlüssel", "Chave de segurança"}
	netshKeyPresent = []string{"present", "presente", "présent", "vorhanden"}
)

// netshPassword reads `netsh wlan show profile name=… key=clear`.
func netshPassword(out string) (string, error) {
	if k := parse.NetshField(out, parse.NetshKey...); k != "" {
		return k, nil
	}
	// A key exists but netsh did not show it: Windows needs elevation for it.
	state := strings.ToLower(parse.NetshField(out, netshSecKey...))
	for _, p := range netshKeyPresent {
		if state == p {
			return "", ErrDenied
		}
	}
	return "", nil
}

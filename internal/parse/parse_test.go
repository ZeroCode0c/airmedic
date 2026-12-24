package parse

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func eq[T any](t *testing.T, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestSplitNmcli(t *testing.T) {
	eq(t, SplitNmcli(`*:Home:59:149:5745 MHz:WPA2:AA\:BB\:CC\:DD\:EE\:FF`),
		[]string{"*", "Home", "59", "149", "5745 MHz", "WPA2", "AA:BB:CC:DD:EE:FF"})
	eq(t, SplitNmcli(`a\\b:c`), []string{`a\b`, "c"})
	eq(t, SplitNmcli(""), []string{""})
	eq(t, SplitNmcli(`trailing\`), []string{`trailing\`})
}

func TestSplitNmcliRoundTrip(t *testing.T) {
	esc := strings.NewReplacer(`\`, `\\`, `:`, `\:`)
	rapid.Check(t, func(t *rapid.T) {
		fields := rapid.SliceOfN(rapid.String(), 1, 6).Draw(t, "fields")
		parts := make([]string, len(fields))
		for i, f := range fields {
			parts[i] = esc.Replace(f)
		}
		if got := SplitNmcli(strings.Join(parts, ":")); !reflect.DeepEqual(got, fields) {
			t.Fatalf("got %q, want %q", got, fields)
		}
	})
}

func TestNmcliWifiList(t *testing.T) {
	list := NmcliWifiList(fixture(t, "nmcli-wifi-list.txt"))
	if len(list) != 4 {
		t.Fatalf("len %d", len(list))
	}
	a := list[0]
	if !a.InUse || a.SSID != "Home/0" || *a.SignalPct != 59 || *a.Channel != 149 || *a.FreqMHz != 5745 ||
		a.Security != "WPA2" || a.BSSID != "02:00:5E:10:00:01" {
		t.Fatalf("active: %+v", a)
	}
	if list[2].SSID != "Cafe:Guest" || list[2].Security != "" || list[2].InUse {
		t.Fatalf("colon ssid / open: %+v", list[2])
	}
	if list[3].SSID != "" || list[3].SignalPct != nil { // hidden network, empty signal
		t.Fatalf("hidden: %+v", list[3])
	}
}

func TestNmcliDevicesAndConnections(t *testing.T) {
	d := NmcliDevices("wlan0:wifi:connected:Home\\:5G\nenp3s0:ethernet:unavailable:\nlo:loopback:connected (externally):lo")
	eq(t, d[0], NmcliDevice{"wlan0", "wifi", "connected", "Home:5G"})
	// Regression: `list` showed VPNs and wired profiles as Wi-Fi networks.
	eq(t, NmcliWifiConnections("Home:802-11-wireless\nWired:802-3-ethernet\nwg0:wireguard\nCafe\\:Guest:802-11-wireless"),
		[]string{"Home", "Cafe:Guest"})
	eq(t, NmcliValue(`p\:ss\\word`+"\n"), `p:ss\word`)
}

func TestKeyMgmt(t *testing.T) {
	for km, want := range map[string]string{"": "", "none": "WEP", "sae": "WPA3", "wpa-psk": "WPA2", "wpa-eap": "WPA2", "owe": "owe"} {
		eq(t, KeyMgmtSecurity(km), want)
	}
}

func TestSignalConversions(t *testing.T) {
	for pct, want := range map[int]int{100: -40, 0: -100, 50: -70, 150: -40, -5: -100, 59: -65} {
		eq(t, NMQualityToDBm(pct), want)
	}
	for pct, want := range map[int]int{100: -50, 50: -75, 0: -100, 84: -58} {
		eq(t, PercentToDBm(pct), want)
	}
	eq(t, ProcNetWireless(fixture(t, "proc-net-wireless.txt")), map[string]int{"wlp13s0f3u1i2": -57})
	// Regression: some drivers report an unsigned byte.
	eq(t, ProcNetWireless("wlan0: 0000   46.  192.  0  0 0 0 0 0 0"), map[string]int{"wlan0": -64})
	// A level of 0 is "no reading", not a signal.
	eq(t, ProcNetWireless("wlan0: 0000   0.  0.  0  0 0 0 0 0 0"), map[string]int{})
}

func TestIwLink(t *testing.T) {
	l := ParseIwLink(fixture(t, "iw-link.txt"))
	if l.SSID != "HomeOffice" || *l.Signal != -61 || *l.FreqMHz != 5180 || l.Bitrate != "433.3 MBit/s" {
		t.Fatalf("%+v", l)
	}
	if l := ParseIwLink("Not connected."); l.Signal != nil || l.SSID != "" {
		t.Fatalf("%+v", l)
	}
}

func TestChannelsAndBands(t *testing.T) {
	for f, ch := range map[int]int{2412: 1, 2484: 14, 5745: 149, 5975: 5, 5180: 36, 1000: 0} {
		eq(t, FreqToChannel(f), ch)
	}
	eq(t, BandOf(6, 0), "2.4")
	eq(t, BandOf(36, 0), "5")
	eq(t, BandOf(5, 5975), "6")
	eq(t, BandOf(0, 0), "")
}

func TestIwSurveyDump(t *testing.T) {
	out := fixture(t, "iw-survey-dump.txt")
	s := IwSurveyDump(out, 0)
	if s == nil || s.FreqMHz != 5180 || *s.NoiseDBm != -95 || *s.ActiveMs != 120000 || *s.BusyMs != 30000 ||
		*s.RxMs != 25000 || *s.TxMs != 3000 {
		t.Fatalf("%+v", s)
	}
	eq(t, *ChannelBusyPct(*s), 25.0)
	b := IwSurveyDump(out, 5170)
	if b == nil || *b.ActiveMs != 300 || *b.BusyMs != 20 || b.RxMs != nil {
		t.Fatalf("%+v", b)
	}
	if IwSurveyDump(out, 5200) != nil || IwSurveyDump("", 0) != nil {
		t.Fatal("expected nil")
	}
	later := *s
	later.ActiveMs, later.BusyMs = ptr(*s.ActiveMs+1000), ptr(*s.BusyMs+600)
	eq(t, *ChannelBusyDelta(*s, later), 60.0)
	if ChannelBusyDelta(*s, *s) != nil {
		t.Fatal("no time passed")
	}
	zero := *s
	zero.ActiveMs = ptr[int64](0)
	if ChannelBusyPct(zero) != nil {
		t.Fatal("zero active")
	}
}

func TestIwStationDump(t *testing.T) {
	s := IwStationDump(fixture(t, "iw-station-dump.txt"))
	got := []any{deref(s.TxPackets), deref(s.TxRetries), deref(s.TxFailed), deref(s.RxPackets),
		deref(s.SignalDBm), deref(s.SignalAvgDBm), deref(s.TxBitrate), deref(s.RxBitrate)}
	eq(t, got, []any{int64(2959980), int64(1200), int64(3), int64(3348576), -67, -65, 433.3, 325.0})
	if IwStationDump("Not connected.") != nil {
		t.Fatal("expected nil")
	}
	after := *s
	after.TxPackets, after.TxRetries = ptr(*s.TxPackets+200), ptr(*s.TxRetries+30)
	eq(t, *RetryRatePct(*s, after), 15.0)
	few := *s
	few.TxPackets, few.TxRetries = ptr(*s.TxPackets+5), ptr(*s.TxRetries+1)
	if RetryRatePct(*s, few) != nil {
		t.Fatal("too little traffic")
	}
	missing := *s
	missing.TxRetries = nil
	if RetryRatePct(*s, missing) != nil {
		t.Fatal("missing counter")
	}
	reset := *s
	reset.TxPackets, reset.TxRetries = ptr(*s.TxPackets+100), ptr[int64](0)
	if RetryRatePct(*s, reset) != nil {
		t.Fatal("counter reset")
	}
}

func TestWifiQR(t *testing.T) {
	eq(t, EscapeWifi(`a;b,c:d\e"f`), `a\;b\,c\:d\\e\"f`)
	eq(t, WifiQRPayload("My;Net", "p:ss", "WPA2", false), `WIFI:T:WPA;S:My\;Net;P:p\:ss;;`)
	eq(t, WifiQRPayload("Open", "", "", false), "WIFI:T:nopass;S:Open;;")
	eq(t, WifiQRPayload("Old", "abcde", "WEP", false), "WIFI:T:WEP;S:Old;P:abcde;;")
	eq(t, WifiQRPayload("Hid", "x", "WPA3", true), "WIFI:T:WPA;S:Hid;P:x;H:true;;")
}

func TestWifiQRNeverBreaksOut(t *testing.T) {
	field := regexp.MustCompile(`(?:\\.|[^;\\])*;`)
	unesc := regexp.MustCompile(`\\(.)`)
	rapid.Check(t, func(t *rapid.T) {
		ssid := rapid.StringN(1, 30, -1).Draw(t, "ssid")
		pw := rapid.StringN(1, 30, -1).Draw(t, "pw")
		p := WifiQRPayload(ssid, pw, "WPA2", false)
		fs := field.FindAllString(strings.TrimPrefix(p, "WIFI:"), -1)
		if len(fs) < 3 || fs[0] != "T:WPA;" {
			t.Fatalf("fields %q", fs)
		}
		if got := unesc.ReplaceAllString(strings.TrimSuffix(fs[1], ";")[2:], "$1"); got != ssid {
			t.Fatalf("ssid %q != %q", got, ssid)
		}
		if got := unesc.ReplaceAllString(strings.TrimSuffix(fs[2], ";")[2:], "$1"); got != pw {
			t.Fatalf("pw %q != %q", got, pw)
		}
	})
}

func TestNetsh(t *testing.T) {
	en := fixture(t, "netsh-interfaces-en.txt")
	eq(t, NetshField(en, NetshName...), "Wi-Fi")
	eq(t, NetshField(en, NetshSSID...), "HomeNet")
	eq(t, NetshField(en, NetshBSSID...), "02:00:00:00:00:01")
	eq(t, NetshField(en, NetshSignal...), "84%")
	eq(t, NetshField(en, NetshAuth...), "WPA2-Personal")
	eq(t, NetshField(en, NetshRadio...), "802.11ax")
	eq(t, NetshBandOf(NetshField(en, NetshBand...)), "5")
	// Regression: field names are translated on non-English Windows.
	es := fixture(t, "netsh-interfaces-es.txt")
	eq(t, NetshField(es, NetshName...), "Wi-Fi")
	eq(t, NetshField(es, NetshSignal...), "60%")
	eq(t, NetshField(es, NetshChannel...), "6")
	eq(t, NetshField(es, NetshAuth...), "WPA2-Personal")
	eq(t, NetshField(es, NetshRadio...), "802.11ac")
	eq(t, NetshBandOf(NetshField(es, NetshBand...)), "2.4")
	eq(t, NetshField(es, "Nope"), "")

	n := NetshNeighbors(fixture(t, "netsh-networks-en.txt"))
	if len(n) != 3 || n[0].Channel != 36 || *n[0].SignalDBm != -58 || n[1].Channel != 1 || *n[1].SignalDBm != -85 ||
		*n[2].SignalDBm != -75 {
		t.Fatalf("%+v", n)
	}
	eq(t, NetshProfiles(fixture(t, "netsh-profiles-es.txt")), []string{"CasaNet", "Cafe: Guest"})
}

func TestMacOS(t *testing.T) {
	a := ParseAirport(fixture(t, "airport-I.txt"))
	if a == nil || a.SSID != "HomeNet" || *a.RSSI != -58 || *a.Noise != -92 || a.Channel != 149 ||
		a.Security != "wpa2-psk" || a.Radio != "585 Mbps" {
		t.Fatalf("%+v", a)
	}
	if ParseAirport("WARNING: The airport command line tool is deprecated") != nil {
		t.Fatal("expected nil")
	}
	sp := ParseSystemProfiler(fixture(t, "system_profiler.json"), "en0")
	if sp == nil || sp.SSID != "HomeNet" || *sp.Signal != -55 || *sp.Noise != -94 || sp.Channel != 149 ||
		sp.Band != "5" || sp.Security != "WPA2 PERSONAL" || sp.Radio != "802.11ac" {
		t.Fatalf("%+v", sp)
	}
	if len(sp.Neighbors) != 2 || *sp.Neighbors[0].SignalDBm != -70 || sp.Neighbors[1].Channel != 6 || sp.Neighbors[1].SignalDBm != nil {
		t.Fatalf("%+v", sp.Neighbors)
	}
	red := ParseSystemProfiler(fixture(t, "system_profiler-redacted.json"), "en0")
	if red.SSID != "" || red.Band != "2.4" || red.Neighbors != nil {
		t.Fatalf("%+v", red)
	}
	if ParseSystemProfiler("not json", "en0") != nil {
		t.Fatal("expected nil")
	}
	eq(t, MacWifiIface("Hardware Port: Ethernet\nDevice: en1\n\nHardware Port: Wi-Fi\nDevice: en0\n"), "en0")
	eq(t, MacAirportNetwork("Current Wi-Fi Network: Home Net\n"), "Home Net")
	eq(t, MacIpconfigSSID("  SSID : <redacted>\n"), "")
	eq(t, MacIpconfigSSID("  SSID : Home\n"), "Home")
	eq(t, MacPreferredNetworks("Preferred networks on en0:\n\tHome\n\tCafe Guest\n"), []string{"Home", "Cafe Guest"})
}

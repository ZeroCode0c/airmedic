package wifi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"pgregory.net/rapid"

	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/parse"
	"github.com/ZeroCode0c/airmedic/internal/report"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestQualityOf(t *testing.T) {
	cases := map[int]Quality{-30: Excellent, -50: Excellent, -51: Good, -60: Good, -70: Fair, -80: Weak, -81: VeryWeak}
	for dbm, want := range cases {
		if got := QualityOf(measure.Of(dbm, "t")); got != want {
			t.Errorf("%d: %s, want %s", dbm, got, want)
		}
	}
	// Regression: a missing reading (0 or none) is unknown, not excellent.
	for _, m := range []measure.M[int]{measure.Of(0, "t"), measure.None[int]("x"), measure.NoneAs[int](measure.Unsupported, "x"), {}} {
		if got := QualityOf(m); got != Unknown {
			t.Errorf("%+v: %s", m, got)
		}
	}
	if QualityOf(measure.Est(-65, "nmcli", "pct")) != Fair {
		t.Error("estimated values are graded too")
	}
}

func TestQualityMonotonic(t *testing.T) {
	rank := map[Quality]int{VeryWeak: 0, Weak: 1, Fair: 2, Good: 3, Excellent: 4}
	rapid.Check(t, func(t *rapid.T) {
		a := rapid.IntRange(-120, -1).Draw(t, "a")
		b := rapid.IntRange(a, -1).Draw(t, "b")
		if rank[QualityOf(measure.Of(b, "t"))] < rank[QualityOf(measure.Of(a, "t"))] {
			t.Fatalf("%d graded better than %d", a, b)
		}
	})
}

func nb(ch int, dbm ...int) report.Neighbor {
	n := report.Neighbor{Channel: ch}
	if len(dbm) > 0 {
		n.SignalDBm = &dbm[0]
	}
	return n
}

func TestCongestion(t *testing.T) {
	c := Congestion(6, "2.4", []report.Neighbor{nb(1), nb(3), nb(6), nb(9), nb(11), nb(36)})
	// 3 and 9 are 3 channels away (0.4), 6 is co-channel (1); unknown signal weighs 0.5.
	if c.Level != "low" || c.Count != 3 || *c.Weighted != 0.9 {
		t.Fatalf("%+v %v", c, *c.Weighted)
	}
	if c := Congestion(1, "2.4", []report.Neighbor{nb(11), nb(36)}); c.Level != "low" || c.Count != 0 {
		t.Fatalf("%+v", c)
	}
	if c := Congestion(149, "5", []report.Neighbor{nb(149), nb(153), nb(1), nb(36)}); c.Level != "low" || c.Count != 1 {
		t.Fatalf("%+v", c)
	}
	eight := make([]report.Neighbor, 8)
	for i := range eight {
		eight[i] = nb(36)
	}
	if c := Congestion(36, "5", eight); c.Level != "high" || c.Count != 8 {
		t.Fatalf("%+v", c)
	}
	// Strength matters: one strong neighbour outweighs several faint ones.
	strong := Congestion(36, "5", []report.Neighbor{nb(36, -50)})
	faint := Congestion(36, "5", []report.Neighbor{nb(36, -94), nb(36, -94), nb(36, -94)})
	if *strong.Weighted <= *faint.Weighted {
		t.Fatalf("strong %v faint %v", *strong.Weighted, *faint.Weighted)
	}
	if c := Congestion(6, "2.4", nil); c.Level != "unknown" || c.Weighted != nil {
		t.Fatalf("%+v", c)
	}
	if c := Congestion(0, "", []report.Neighbor{nb(1)}); c.Level != "unknown" {
		t.Fatalf("%+v", c)
	}
	if c := Congestion(6, "2.4", []report.Neighbor{}); c.Level != "low" || *c.Weighted != 0 {
		t.Fatalf("empty scan is a real 'nobody around': %+v", c)
	}
}

func TestCongestionMonotonicInSignal(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		band := rapid.SampledFrom([]string{"2.4", "5"}).Draw(t, "band")
		chGen := rapid.IntRange(1, 13)
		if band == "5" {
			chGen = rapid.SampledFrom([]int{36, 40, 44, 149, 153})
		}
		ch := chGen.Draw(t, "ch")
		n := rapid.IntRange(1, 10).Draw(t, "n")
		ns := make([]report.Neighbor, n)
		for i := range ns {
			ns[i] = nb(chGen.Draw(t, "nch"), rapid.IntRange(-100, -30).Draw(t, "sig"))
		}
		before := Congestion(ch, band, ns)
		i := rapid.IntRange(0, n-1).Draw(t, "i")
		louder := append([]report.Neighbor(nil), ns...)
		v := *ns[i].SignalDBm + rapid.IntRange(0, 40).Draw(t, "up")
		louder[i].SignalDBm = &v
		after := Congestion(ch, band, louder)
		if *after.Weighted < *before.Weighted || after.Count != before.Count {
			t.Fatalf("louder neighbour lowered congestion: %v → %v", *before.Weighted, *after.Weighted)
		}
		more := Congestion(ch, band, append(append([]report.Neighbor(nil), ns...), nb(ch, -40)))
		if *more.Weighted < *before.Weighted {
			t.Fatal("adding a co-channel neighbour lowered congestion")
		}
	})
}

func TestOverlapAndWeight(t *testing.T) {
	for d, want := range map[int]float64{0: 1, 1: .8, -2: .8, 3: .4, 4: .4, 5: 0} {
		if got := OverlapFactor("2.4", d); got != want {
			t.Errorf("2.4 delta %d: %v", d, got)
		}
	}
	if OverlapFactor("5", 4) != 0 || OverlapFactor("6", 0) != 1 {
		t.Error("5/6 GHz only collide on the same channel")
	}
	for dbm, want := range map[int]float64{-95: 0, -120: 0, -60: 1, -30: 1} {
		if got := SignalWeight(&dbm); got != want {
			t.Errorf("%d: %v", dbm, got)
		}
	}
	if SignalWeight(nil) != 0.5 {
		t.Error("unknown signal weighs 0.5")
	}
}

func i64(v int64) *int64 { return &v }

func TestRetryFromStations(t *testing.T) {
	a := parse.Station{TxPackets: i64(1000), TxRetries: i64(100)}
	b := parse.Station{TxPackets: i64(1200), TxRetries: i64(130)}
	m := retryFromStations(a, b, SrcNL80211, "StationInfo delta 1.5s")
	if v, ok := m.Get(); !ok || v != 15 || m.Source != SrcNL80211 || m.Method == "" {
		t.Fatalf("%+v", m)
	}
	// Regression: this laptop's driver keeps retries at 0 with millions of frames.
	zero := retryFromStations(parse.Station{TxPackets: i64(5e6), TxRetries: i64(0)}, parse.Station{TxPackets: i64(5e6 + 900), TxRetries: i64(0)}, SrcNL80211, "x")
	if zero.Kind != measure.Unsupported {
		t.Fatalf("flat zero counters must not read as a clean link: %+v", zero)
	}
	few := retryFromStations(a, parse.Station{TxPackets: i64(1005), TxRetries: i64(101)}, SrcIw, "x")
	if few.OK() || few.Kind != measure.Unavailable {
		t.Fatalf("%+v", few)
	}
	if retryFromStations(parse.Station{TxPackets: i64(1)}, b, SrcIw, "x").Kind != measure.Unsupported {
		t.Fatal("missing counter")
	}
}

func TestBusyFromSurveys(t *testing.T) {
	a := &parse.Survey{FreqMHz: 5180, ActiveMs: i64(120000), BusyMs: i64(30000)}
	b := &parse.Survey{FreqMHz: 5180, ActiveMs: i64(121000), BusyMs: i64(30600)}
	m := busyFromSurveys(a, b, SrcNL80211, "SurveyInfo", time.Second)
	if v, _ := m.Get(); v != 60 || m.Method != "SurveyInfo delta 1s" {
		t.Fatalf("%+v", m)
	}
	cum := busyFromSurveys(a, nil, SrcIw, "iw survey dump", time.Second)
	if v, _ := cum.Get(); v != 25 || cum.Method != "iw survey dump cumulative since driver start" {
		t.Fatalf("%+v", cum)
	}
	if busyFromSurveys(nil, nil, SrcIw, "x", time.Second).Kind != measure.Unsupported {
		t.Fatal("no survey → unsupported")
	}
	zero := &parse.Survey{ActiveMs: i64(0), BusyMs: i64(0)}
	if busyFromSurveys(zero, zero, SrcIw, "x", time.Second).Kind != measure.Unsupported {
		t.Fatal("zero active time")
	}
}

func TestAPSecurity(t *testing.T) {
	cases := []struct {
		flags, wpa, rsn uint32
		want            string
	}{
		{0, 0, 0, ""},
		{1, 0, 0, "WEP"},
		{1, 0, 0x188, "WPA2"},
		{1, 0x188, 0x188, "WPA1 WPA2"},
		{1, 0, 0x588, "WPA2 WPA3"}, // transition mode
		{1, 0, 0x488, "WPA3"},
		{1, 0, 0x288, "WPA2 802.1X"},
		{0, 0, 0x888, "OWE"},
	}
	for _, c := range cases {
		if got := apSecurity(c.flags, c.wpa, c.rsn); got != c.want {
			t.Errorf("%x/%x/%x: %q want %q", c.flags, c.wpa, c.rsn, got, c.want)
		}
	}
	// The QR code must still say WEP only for WEP networks.
	if parse.WifiAuthType(apSecurity(1, 0, 0x588), "pw") != "WPA" || parse.WifiAuthType(apSecurity(1, 0, 0), "pw") != "WEP" {
		t.Error("QR auth type")
	}
}

func TestNMSettings(t *testing.T) {
	s := map[string]map[string]dbus.Variant{
		"connection":               {"id": dbus.MakeVariant("Home 5G"), "type": dbus.MakeVariant("802-11-wireless")},
		"802-11-wireless":          {"ssid": dbus.MakeVariant([]byte("Home:5G"))},
		"802-11-wireless-security": {"key-mgmt": dbus.MakeVariant("sae")},
	}
	p := parseNMSettings(s)
	if p != (nmProfile{ID: "Home 5G", SSID: "Home:5G", KeyMgmt: "sae", Wifi: true}) {
		t.Fatalf("%+v", p)
	}
	vpn := parseNMSettings(map[string]map[string]dbus.Variant{"connection": {"id": dbus.MakeVariant("work"), "type": dbus.MakeVariant("vpn")}})
	if vpn.Wifi {
		t.Fatal("regression: VPN profiles listed as Wi-Fi")
	}
	// WEP keys live in wep-key0, not psk.
	if got := secretFrom(map[string]map[string]dbus.Variant{"802-11-wireless-security": {"wep-key0": dbus.MakeVariant("abcde")}}); got != "abcde" {
		t.Fatalf("wep: %q", got)
	}
	if got := secretFrom(map[string]map[string]dbus.Variant{"802-11-wireless-security": {"psk": dbus.MakeVariant("p:ss"), "wep-key0": dbus.MakeVariant("x")}}); got != "p:ss" {
		t.Fatalf("psk: %q", got)
	}
	if secretFrom(nil) != "" {
		t.Fatal("nil")
	}
}

func TestDBusErrors(t *testing.T) {
	denied := dbus.Error{Name: "org.freedesktop.NetworkManager.Settings.PermissionDenied"}
	none := &dbus.Error{Name: "org.freedesktop.NetworkManager.Settings.Connection.NoSecrets"}
	if !isDenied(denied) || isDenied(none) || isDenied(nil) || isDenied(errors.New("boom")) {
		t.Error("isDenied")
	}
	if !isNoSecrets(none) || isNoSecrets(denied) {
		t.Error("isNoSecrets")
	}
}

func TestWinInfo(t *testing.T) {
	en := winInfo(fixture(t, "netsh-interfaces-en.txt"), fixture(t, "netsh-networks-en.txt"))
	if en.Iface != "Wi-Fi" || en.SSID != "HomeNet" || en.Channel != 36 || en.Band != "5" || en.Security != "WPA2-Personal" || en.Radio != "802.11ax" {
		t.Fatalf("%+v", en)
	}
	if v, _ := en.Signal.Get(); en.Signal.Kind != measure.Estimated || v != -58 || en.Signal.Basis == "" {
		t.Fatalf("netsh signal is an estimate: %+v", en.Signal)
	}
	if en.Noise.Kind != measure.Unsupported {
		t.Fatal("noise")
	}
	// Our own AP (ch 36) is dropped once; the other ch-36 AP and the ch-1 one stay.
	if len(en.Neighbors) != 2 || en.Neighbors[0].Channel != 1 || en.Neighbors[1].Channel != 36 {
		t.Fatalf("%+v", en.Neighbors)
	}
	es := winInfo(fixture(t, "netsh-interfaces-es.txt"), "")
	if es.SSID != "CasaNet" || es.Channel != 6 || es.Band != "2.4" || es.Neighbors != nil {
		t.Fatalf("%+v", es)
	}
	if v, _ := es.Signal.Get(); v != -70 {
		t.Fatalf("%+v", es.Signal)
	}
	if off := winInfo("There is 1 interface on the system:\r\n    Name : Wi-Fi\r\n    State : disconnected\r\n", ""); off.SSID != "" || off.Signal.OK() {
		t.Fatalf("%+v", off)
	}
}

func TestNetshPassword(t *testing.T) {
	if pw, err := netshPassword(fixture(t, "netsh-profile-key-es.txt")); pw != "s3cr3t;pass" || err != nil {
		t.Fatalf("%q %v", pw, err)
	}
	if _, err := netshPassword(fixture(t, "netsh-profile-nokey-en.txt")); !errors.Is(err, ErrDenied) {
		t.Fatalf("key present but hidden → denied, got %v", err)
	}
	if pw, err := netshPassword(fixture(t, "netsh-profile-open-en.txt")); pw != "" || err != nil {
		t.Fatalf("open: %q %v", pw, err)
	}
}

func TestBitrate(t *testing.T) {
	for bps, want := range map[int]string{433_300_000: "433.3 MBit/s", 6_000_000: "6.0 MBit/s", 0: ""} {
		if got := bitrate(bps); got != want {
			t.Errorf("%d: %q", bps, got)
		}
	}
}

func TestSleepCtx(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if sleepCtx(ctx, time.Hour) == nil {
		t.Fatal("cancelled context must stop the wait")
	}
}

// Real hardware: AIRMEDIC_HW_TEST=1 go test ./internal/wifi -run HW -v
func TestHWCurrent(t *testing.T) {
	if os.Getenv("AIRMEDIC_HW_TEST") != "1" {
		t.Skip("set AIRMEDIC_HW_TEST=1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	info, err := Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("connected=%v band=%s channel=%d signal=%s/%s/%s quality=%s noise=%s neighbors=%d",
		info.SSID != "", info.Band, info.Channel, info.Signal.Kind, info.Signal.Source, info.Signal.Method,
		QualityOf(info.Signal), info.Noise.Kind, len(info.Neighbors))
	busy := ChannelBusy(ctx, info.Iface, 0)
	retry := RetryRate(ctx, info.Iface, 1500*time.Millisecond)
	t.Logf("busy=%s %s %s retry=%s %s %s", busy.Kind, busy.Source, busy.Reason, retry.Kind, retry.Source, retry.Reason)
}

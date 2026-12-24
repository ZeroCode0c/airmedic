package lan

import (
	"reflect"
	"testing"
)

func ips(d []Device) []string {
	var s []string
	for _, x := range d {
		s = append(s, x.IP)
	}
	return s
}

func TestIPNeigh(t *testing.T) {
	out := "192.168.1.1 dev wlan0 lladdr b8:27:eb:00:11:22 REACHABLE\n192.168.1.9 dev wlan0  FAILED\n192.168.1.7 dev wlan0 lladdr 01:00:5e:00:00:fb STALE\n192.168.1.5 dev wlan0 lladdr 5a:11:22:33:44:55 STALE"
	d := IPNeigh(out)
	if !reflect.DeepEqual(ips(d), []string{"192.168.1.1", "192.168.1.5"}) || d[0].Vendor != "Raspberry Pi" || d[1].Vendor != "Private (random MAC)" {
		t.Fatalf("%+v", d)
	}
}

func TestProcNetArp(t *testing.T) {
	out := "IP address       HW type     Flags       HW address            Mask     Device\n" +
		"192.168.1.1      0x1         0x2         b8:27:eb:00:11:22     *        wlan0\n" +
		"192.168.1.9      0x1         0x0         00:00:00:00:00:00     *        wlan0\n" +
		"192.168.1.255    0x1         0x2         ff:ff:ff:ff:ff:ff     *        wlan0\n"
	if d := ProcNetArp(out); len(d) != 1 || d[0].MAC != "b8:27:eb:00:11:22" {
		t.Fatalf("%+v", d)
	}
	if ProcNetArp("") != nil {
		t.Fatal()
	}
}

func TestArpUnixNormalisesShortMACs(t *testing.T) {
	d := ArpUnix("router.lan (192.168.1.1) at a:b:c:d:e:f on en0 ifscope [ethernet]\n? (192.168.1.255) at ff:ff:ff:ff:ff:ff on en0")
	want := []Device{{IP: "192.168.1.1", MAC: "0a:0b:0c:0d:0e:0f", Hostname: "router.lan", Vendor: "Private (random MAC)"}}
	if !reflect.DeepEqual(d, want) {
		t.Fatalf("%+v", d)
	}
}

func TestArpWindows(t *testing.T) {
	d := ArpWindows("  192.168.1.1          b8-27-eb-00-11-22     dynamic\r\n  192.168.1.255        ff-ff-ff-ff-ff-ff     static")
	if len(d) != 1 || d[0].MAC != "b8:27:eb:00:11:22" {
		t.Fatalf("%+v", d)
	}
}

func TestNbtstat(t *testing.T) {
	if NbtstatName("    Name               Type         Status\n    ---------------------------------------------\n    DESKTOP-1      <00>  UNIQUE      Registered\n") != "desktop-1" {
		t.Fatal()
	}
}

func TestGuessVendor(t *testing.T) {
	if GuessVendor("00:1a:2b:00:00:00") != "Cisco" || GuessVendor("00:00:00:00:00:01") != "Unknown" || GuessVendor("x") != "Unknown" {
		t.Fatal()
	}
}

func TestDedupeSortsNumerically(t *testing.T) {
	d := Dedupe([]Device{{IP: "192.168.1.10"}, {IP: "192.168.1.9", MAC: "a"}, {IP: "192.168.1.9", MAC: "b"}, {IP: "192.168.1.100"}})
	if !reflect.DeepEqual(ips(d), []string{"192.168.1.9", "192.168.1.10", "192.168.1.100"}) || d[0].MAC != "a" {
		t.Fatalf("%+v", d)
	}
}

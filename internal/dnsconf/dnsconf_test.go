package dnsconf

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
	"pgregory.net/rapid"
)

func TestResolvConf(t *testing.T) {
	got := ResolvConf("# x\nnameserver 1.1.1.1\nnameserver 2606:4700:4700::1111\nnameserver 1.1.1.1\nnameserver fe80::1%wlan0\n")
	if !reflect.DeepEqual(got, []string{"1.1.1.1", "2606:4700:4700::1111", "fe80::1"}) {
		t.Fatal(got)
	}
}

func TestResolvectl(t *testing.T) {
	out := "Global:\nLink 2 (enp3s0):\nLink 3 (wlan0): 192.168.1.1 8.8.8.8#dns.google\nLink 4 (tun0): 10.0.0.1"
	if got := ResolvectlDNS(out); !reflect.DeepEqual(got, []string{"192.168.1.1", "8.8.8.8", "10.0.0.1"}) {
		t.Fatal(got)
	}
}

func TestOnlyStubs(t *testing.T) {
	if !onlyStubs([]string{"127.0.0.53"}) || !onlyStubs(nil) || onlyStubs([]string{"127.0.0.53", "1.1.1.1"}) {
		t.Fatal()
	}
}

func TestScutilAndIpconfig(t *testing.T) {
	if got := Scutil("resolver #1\n  nameserver[0] : 192.168.1.1\n  nameserver[1] : 2001:db8::1\nresolver #2\n  nameserver[0] : 192.168.1.1\n"); !reflect.DeepEqual(got, []string{"192.168.1.1", "2001:db8::1"}) {
		t.Fatal(got)
	}
	b, _ := os.ReadFile("testdata/ipconfig-es.txt")
	if got := IpconfigAll(string(b)); !reflect.DeepEqual(got, []string{"192.168.1.1", "8.8.8.8"}) {
		t.Fatal(got)
	}
}

func TestValidate(t *testing.T) {
	if _, err := Validate("", " "); !errors.Is(err, ErrMissing) {
		t.Fatal(err)
	}
	for _, bad := range []string{"1.1.1", "1.1.1.1;rm -rf /", "fe80::1%eth0", "1.1.1.1:53", "dns.google", "01.1.1.1"} {
		if _, err := Validate(bad, ""); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q accepted", bad)
		}
	}
	got, err := Validate(" 1.1.1.1 ", "2606:4700:4700::1111")
	if err != nil || !reflect.DeepEqual(got, []string{"1.1.1.1", "2606:4700:4700::1111"}) {
		t.Fatal(got, err)
	}
	if got, _ := Validate("", "8.8.8.8"); !reflect.DeepEqual(got, []string{"8.8.8.8"}) {
		t.Fatal(got)
	}
}

func TestValidateProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var a netip.Addr
		if rapid.Bool().Draw(t, "v6") {
			a = netip.AddrFrom16([16]byte(rapid.SliceOfN(rapid.Byte(), 16, 16).Draw(t, "b")))
		} else {
			a = netip.AddrFrom4([4]byte(rapid.SliceOfN(rapid.Byte(), 4, 4).Draw(t, "b")))
		}
		if got, err := Validate(a.String(), ""); err != nil || got[0] != a.String() {
			t.Fatalf("valid %s rejected: %v", a, err)
		}
		junk := rapid.StringMatching(`[g-z;|&$ ]{1,12}`).Draw(t, "junk")
		if strings.TrimSpace(junk) != "" {
			if _, err := Validate(a.String()+junk, ""); err == nil {
				t.Fatalf("garbage %q accepted", a.String()+junk)
			}
		}
	})
}

func TestNmcliSetArgs(t *testing.T) {
	got := NmcliSetArgs("Home: 5G", []string{"1.1.1.1", "2606:4700:4700::1111", "8.8.8.8"})
	want := []string{"connection", "modify", "id", "Home: 5G", "ipv4.dns", "1.1.1.1 8.8.8.8", "ipv4.ignore-auto-dns", "yes",
		"ipv6.dns", "2606:4700:4700::1111", "ipv6.ignore-auto-dns", "yes"}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestSplitNmcli(t *testing.T) {
	if got := splitNmcli(`My\:Net:802-11-wireless`); !reflect.DeepEqual(got, []string{"My:Net", "802-11-wireless"}) {
		t.Fatal(got)
	}
}

func TestApplyDNSStatic(t *testing.T) {
	s := Settings{
		"connection":               {"id": dbus.MakeVariant("Home")},
		"802-11-wireless-security": {"psk": dbus.MakeVariant("secret")},
		"ipv4":                     {"method": dbus.MakeVariant("auto")},
	}
	ApplyDNS(s, []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("8.8.8.8")}, nil, true)
	u := s["ipv4"]["dns"].Value().([]uint32)
	var b [4]byte
	binary.NativeEndian.PutUint32(b[:], u[0])
	if netip.AddrFrom4(b).String() != "1.1.1.1" || len(u) != 2 {
		t.Fatal("dns must be network-byte-order integers", u)
	}
	if !reflect.DeepEqual(s["ipv4"]["dns-data"].Value(), []string{"1.1.1.1", "8.8.8.8"}) || s["ipv4"]["ignore-auto-dns"].Value() != true {
		t.Fatal(s["ipv4"])
	}
	if _, touched := s["ipv6"]["dns"]; touched {
		t.Fatal("IPv6 must stay untouched when only IPv4 servers are given")
	}
	if s["802-11-wireless-security"]["psk"].Value() != "secret" || s["ipv4"]["method"].Value() != "auto" {
		t.Fatal("other settings must be preserved")
	}
	ApplyDNS(s, nil, []netip.Addr{netip.MustParseAddr("2606:4700:4700::1111")}, true)
	if bs := s["ipv6"]["dns"].Value().([][]byte); len(bs) != 1 || len(bs[0]) != 16 {
		t.Fatal(bs)
	}
}

func TestApplyDNSReset(t *testing.T) {
	s := Settings{"ipv4": {"dns": dbus.MakeVariant([]uint32{1}), "ignore-auto-dns": dbus.MakeVariant(true)}}
	ApplyDNS(s, nil, nil, false)
	if len(s["ipv4"]["dns"].Value().([]uint32)) != 0 || s["ipv4"]["ignore-auto-dns"].Value() != false || s["ipv6"]["ignore-auto-dns"].Value() != false {
		t.Fatal(s)
	}
}

func TestSetRejectsInvalidBeforeTouchingAnything(t *testing.T) {
	if err := Set(t.Context(), []string{"1.1.1.1", "not-an-ip"}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := Set(t.Context(), nil); !errors.Is(err, ErrMissing) {
		t.Fatal(err)
	}
}

func TestDescribe(t *testing.T) {
	if Describe("100.100.100.100") != "Tailscale MagicDNS" || Describe("fd7a:115c:a1e0::53") != "Tailscale MagicDNS" || Describe("10.0.0.1") != "" {
		t.Fatal()
	}
}

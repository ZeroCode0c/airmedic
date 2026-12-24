package dnsconf

import (
	"encoding/binary"
	"errors"
	"net/netip"

	"github.com/godbus/dbus/v5"
)

// errFallback means "NetworkManager over D-Bus is not usable here, try nmcli".
var errFallback = errors.New("networkmanager d-bus unavailable")

// Settings is a NetworkManager connection as GetSettings returns it.
type Settings = map[string]map[string]dbus.Variant

// ApplyDNS edits connection settings in place: static servers (ignore-auto-dns)
// when static, otherwise back to automatic DNS. Both the legacy "dns" key and
// "dns-data" (NM ≥ 1.42) are written so either version reads the same list.
func ApplyDNS(s Settings, v4, v6 []netip.Addr, static bool) {
	for _, fam := range []string{"ipv4", "ipv6"} {
		if s[fam] == nil {
			s[fam] = map[string]dbus.Variant{}
		}
	}
	u32 := make([]uint32, 0, len(v4))
	data4 := make([]string, 0, len(v4))
	for _, a := range v4 {
		b := a.As4()
		u32 = append(u32, binary.NativeEndian.Uint32(b[:])) // network-byte-order integers
		data4 = append(data4, a.String())
	}
	b6 := make([][]byte, 0, len(v6))
	data6 := make([]string, 0, len(v6))
	for _, a := range v6 {
		b := a.As16()
		b6 = append(b6, b[:])
		data6 = append(data6, a.String())
	}
	if static {
		if len(v4) > 0 {
			s["ipv4"]["dns"] = dbus.MakeVariant(u32)
			s["ipv4"]["dns-data"] = dbus.MakeVariant(data4)
			s["ipv4"]["ignore-auto-dns"] = dbus.MakeVariant(true)
		}
		if len(v6) > 0 {
			s["ipv6"]["dns"] = dbus.MakeVariant(b6)
			s["ipv6"]["dns-data"] = dbus.MakeVariant(data6)
			s["ipv6"]["ignore-auto-dns"] = dbus.MakeVariant(true)
		}
		return
	}
	s["ipv4"]["dns"] = dbus.MakeVariant([]uint32{})
	s["ipv4"]["dns-data"] = dbus.MakeVariant([]string{})
	s["ipv4"]["ignore-auto-dns"] = dbus.MakeVariant(false)
	s["ipv6"]["dns"] = dbus.MakeVariant([][]byte{})
	s["ipv6"]["dns-data"] = dbus.MakeVariant([]string{})
	s["ipv6"]["ignore-auto-dns"] = dbus.MakeVariant(false)
}

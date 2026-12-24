package wifi

import (
	"strings"

	"github.com/godbus/dbus/v5"
)

// NetworkManager D-Bus constants (NM-dbus API, stable since NM 1.0).
const (
	nmDest           = "org.freedesktop.NetworkManager"
	nmPath           = "/org/freedesktop/NetworkManager"
	nmSettingsPath   = "/org/freedesktop/NetworkManager/Settings"
	nmIface          = "org.freedesktop.NetworkManager"
	nmDeviceIface    = "org.freedesktop.NetworkManager.Device"
	nmWirelessIface  = "org.freedesktop.NetworkManager.Device.Wireless"
	nmAPIface        = "org.freedesktop.NetworkManager.AccessPoint"
	nmActiveIface    = "org.freedesktop.NetworkManager.Connection.Active"
	nmSettingsIface  = "org.freedesktop.NetworkManager.Settings"
	nmConnIface      = "org.freedesktop.NetworkManager.Settings.Connection"
	nmDeviceTypeWifi = 2
	nmStateActivated = 100

	apFlagPrivacy   = 0x1
	apSecKeyPSK     = 0x100
	apSecKey8021X   = 0x200
	apSecKeySAE     = 0x400
	apSecKeyOWE     = 0x800
	apSecKeyEAPS192 = 0x2000
)

// apSecurity labels an access point from its NM flags like nmcli does
// ("WPA3", "WPA2", "WPA1 WPA2", "WEP", "" for open).
func apSecurity(flags, wpa, rsn uint32) string {
	var parts []string
	if flags&apFlagPrivacy != 0 && wpa == 0 && rsn == 0 {
		return "WEP"
	}
	if wpa != 0 {
		parts = append(parts, "WPA1")
	}
	if rsn&(apSecKeySAE|apSecKeyOWE|apSecKeyEAPS192) != 0 {
		if rsn&(apSecKeyPSK|apSecKey8021X) != 0 {
			parts = append(parts, "WPA2")
		}
		if rsn&apSecKeyOWE != 0 {
			parts = append(parts, "OWE")
		} else {
			parts = append(parts, "WPA3")
		}
	} else if rsn != 0 {
		parts = append(parts, "WPA2")
	}
	if (wpa|rsn)&apSecKey8021X != 0 {
		parts = append(parts, "802.1X")
	}
	return strings.Join(parts, " ")
}

func vget[T any](m map[string]dbus.Variant, key string) (T, bool) {
	var zero T
	v, ok := m[key]
	if !ok {
		return zero, false
	}
	t, ok := v.Value().(T)
	return t, ok
}

// nmProfile is the part of a saved connection's settings airmedic cares about.
type nmProfile struct {
	ID, SSID, KeyMgmt string
	Wifi              bool
}

func parseNMSettings(s map[string]map[string]dbus.Variant) nmProfile {
	var p nmProfile
	if c, ok := s["connection"]; ok {
		p.ID, _ = vget[string](c, "id")
		t, _ := vget[string](c, "type")
		p.Wifi = t == "802-11-wireless"
	}
	if w, ok := s["802-11-wireless"]; ok {
		b, _ := vget[[]byte](w, "ssid")
		p.SSID = string(b)
	}
	if sec, ok := s["802-11-wireless-security"]; ok {
		p.KeyMgmt, _ = vget[string](sec, "key-mgmt")
	}
	return p
}

// secretFrom picks the PSK, else the first WEP key, from a GetSecrets answer.
func secretFrom(s map[string]map[string]dbus.Variant) string {
	sec := s["802-11-wireless-security"]
	if psk, _ := vget[string](sec, "psk"); psk != "" {
		return psk
	}
	k, _ := vget[string](sec, "wep-key0")
	return k
}

// isDenied tells a polkit/permission refusal from other D-Bus errors.
func isDenied(err error) bool {
	if err == nil {
		return false
	}
	var de dbus.Error
	name := err.Error()
	if e, ok := err.(dbus.Error); ok {
		de = e
		name = de.Name
	} else if e, ok := err.(*dbus.Error); ok && e != nil {
		name = e.Name
	}
	return strings.Contains(name, "PermissionDenied") || strings.Contains(name, "NotAuthorized") ||
		strings.Contains(name, "AccessDenied")
}

// isNoSecrets: NM has no secret stored (open network, or kept by a user agent).
func isNoSecrets(err error) bool {
	if err == nil {
		return false
	}
	name := err.Error()
	if e, ok := err.(dbus.Error); ok {
		name = e.Name
	} else if e, ok := err.(*dbus.Error); ok && e != nil {
		name = e.Name
	}
	return strings.Contains(name, "NoSecrets") || strings.Contains(name, "InvalidSetting")
}

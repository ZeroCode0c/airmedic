//go:build linux

package dnsconf

import (
	"context"
	"errors"
	"net/netip"
	"strings"

	"github.com/godbus/dbus/v5"
)

const (
	nmDest  = "org.freedesktop.NetworkManager"
	nmPath  = "/org/freedesktop/NetworkManager"
	nmIface = "org.freedesktop.NetworkManager"
)

// secretSettings may hold secrets that GetSettings leaves out. They are fetched
// and sent back with Update so a DNS change can never drop a Wi-Fi password.
var secretSettings = []string{"802-11-wireless-security", "802-1x"}

// nmSetDNS changes the DNS of the connection active on iface (or the primary
// one) through NetworkManager's D-Bus API and reapplies it without dropping the
// link. It returns an error wrapping errFallback when D-Bus/NM is not usable
// or the secrets cannot be read, so the caller can use nmcli instead.
func nmSetDNS(ctx context.Context, iface string, v4, v6 []netip.Addr, static bool) error {
	conn, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err != nil {
		return errors.Join(errFallback, err)
	}
	defer conn.Close()
	nm := conn.Object(nmDest, nmPath)

	var device dbus.ObjectPath
	if iface != "" {
		if err := nm.CallWithContext(ctx, nmIface+".GetDeviceByIpIface", 0, iface).Store(&device); err != nil {
			return errors.Join(errFallback, err)
		}
	}
	var active dbus.ObjectPath
	if device != "" {
		v, err := conn.Object(nmDest, device).GetProperty(nmIface + ".Device.ActiveConnection")
		if err != nil {
			return errors.Join(errFallback, err)
		}
		active, _ = v.Value().(dbus.ObjectPath)
	} else {
		v, err := nm.GetProperty(nmIface + ".PrimaryConnection")
		if err != nil {
			return errors.Join(errFallback, err)
		}
		active, _ = v.Value().(dbus.ObjectPath)
	}
	if active == "" || active == "/" {
		return ErrNoConnection
	}
	ac := conn.Object(nmDest, active)
	v, err := ac.GetProperty(nmIface + ".Connection.Active.Connection")
	if err != nil {
		return errors.Join(errFallback, err)
	}
	settingsPath, _ := v.Value().(dbus.ObjectPath)
	if device == "" {
		if dv, err := ac.GetProperty(nmIface + ".Connection.Active.Devices"); err == nil {
			if ds, ok := dv.Value().([]dbus.ObjectPath); ok && len(ds) > 0 {
				device = ds[0]
			}
		}
	}

	sc := conn.Object(nmDest, settingsPath)
	const sIface = nmIface + ".Settings.Connection"
	var settings Settings
	if err := sc.CallWithContext(ctx, sIface+".GetSettings", 0).Store(&settings); err != nil {
		return errors.Join(errFallback, err)
	}
	for _, name := range secretSettings {
		if _, ok := settings[name]; !ok {
			continue
		}
		var secrets Settings
		if err := sc.CallWithContext(ctx, sIface+".GetSecrets", 0, name).Store(&secrets); err != nil {
			// Without them, Update could store the connection without its password.
			return errors.Join(errFallback, err)
		}
		for k, vals := range secrets[name] {
			settings[name][k] = vals
		}
	}
	ApplyDNS(settings, v4, v6, static)
	if err := sc.CallWithContext(ctx, sIface+".Update", 0, settings).Err; err != nil {
		if isPermissionDenied(err) {
			return errors.New("dns.err.denied")
		}
		return err
	}
	if device != "" {
		empty := map[string]map[string]dbus.Variant{}
		if conn.Object(nmDest, device).CallWithContext(ctx, nmIface+".Device.Reapply", 0, empty, uint64(0), uint32(0)).Err == nil {
			return nil
		}
	}
	var newActive dbus.ObjectPath
	dev := device
	if dev == "" {
		dev = "/"
	}
	return nm.CallWithContext(ctx, nmIface+".ActivateConnection", 0, settingsPath, dev, dbus.ObjectPath("/")).Store(&newActive)
}

func isPermissionDenied(err error) bool {
	var de dbus.Error
	if errors.As(err, &de) {
		return strings.HasSuffix(de.Name, "PermissionDenied") || strings.HasSuffix(de.Name, "AccessDenied")
	}
	return false
}

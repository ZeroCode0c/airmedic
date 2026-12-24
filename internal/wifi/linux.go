//go:build linux

package wifi

import (
	"context"
	"os"
	"slices"
	"time"

	"github.com/godbus/dbus/v5"
	nl "github.com/mdlayher/wifi"

	"github.com/ZeroCode0c/airmedic/internal/execx"
	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/parse"
	"github.com/ZeroCode0c/airmedic/internal/report"
)

const toolTimeout = 10 * time.Second

// ── Info ────────────────────────────────────────────────────────────

func current(ctx context.Context) (Info, error) {
	start := time.Now()
	info, ok := nmCurrent(ctx)
	if !ok {
		info, ok = nmcliCurrent(ctx)
	}
	if !ok {
		info = nlCurrent(ctx)
	}
	radioDetails(ctx, &info)
	info.Signal = info.Signal.Timed(start, time.Since(start))
	info.Noise = info.Noise.Timed(start, time.Since(start))
	return info, nil
}

// radioDetails replaces NetworkManager's percentage with the real dBm when the
// kernel reports it, and adds noise and bitrate: nl80211 → /proc → iw.
func radioDetails(ctx context.Context, info *Info) {
	if info.Iface == "" {
		info.Signal = measure.NoneAs[int](measure.Unsupported, "no Wi-Fi interface")
		info.Noise = measure.NoneAs[int](measure.Unsupported, "no Wi-Fi interface")
		return
	}
	var sig measure.M[int]
	if st, ok := nlStation(ctx, info.Iface); ok && st.Signal < 0 {
		sig = measure.Of(st.Signal, SrcNL80211).Via("StationInfo")
		if info.Radio == "" {
			info.Radio = bitrate(st.TransmitBitrate)
		}
	} else if lv, ok := procSignal(info.Iface); ok {
		sig = measure.Of(lv, SrcProc).Via("/proc/net/wireless")
	} else if l := parse.ParseIwLink(execx.Run(ctx, toolTimeout, "iw", "dev", info.Iface, "link")); l.Signal != nil && *l.Signal < 0 {
		sig = measure.Of(*l.Signal, SrcIw).Via("iw link")
		if info.Radio == "" {
			info.Radio = l.Bitrate
		}
	}
	if sig.OK() {
		info.Signal = sig
	} else if !info.Signal.OK() && info.SSID != "" {
		info.Signal = measure.NoneAs[int](measure.Unsupported, "the driver reports no signal level")
	} else if !info.Signal.OK() {
		info.Signal = measure.None[int]("not connected")
	}
	info.Noise = noise(ctx, info.Iface, info.FreqMHz)
}

func procSignal(iface string) (int, bool) {
	b, err := os.ReadFile("/proc/net/wireless")
	if err != nil {
		return 0, false
	}
	v, ok := parse.ProcNetWireless(string(b))[iface]
	return v, ok
}

func noise(ctx context.Context, iface string, freq int) measure.M[int] {
	if ss, err := nlSurvey(ctx, iface); err == nil {
		for _, s := range ss {
			if (s.InUse || freq > 0 && s.Frequency == freq) && s.Noise < 0 {
				return measure.Of(s.Noise, SrcNL80211).Via("SurveyInfo")
			}
		}
	}
	if s := parse.IwSurveyDump(execx.Run(ctx, toolTimeout, "iw", "dev", iface, "survey", "dump"), freq); s != nil && s.NoiseDBm != nil {
		return measure.Of(*s.NoiseDBm, SrcIw).Via("iw survey dump")
	}
	return measure.NoneAs[int](measure.Unsupported, "the driver reports no noise floor")
}

// ── NetworkManager over D-Bus ──────────────────────────────────────

type nmBus struct {
	conn *dbus.Conn
	ctx  context.Context
}

func nmConnect(ctx context.Context) (*nmBus, error) {
	c, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	return &nmBus{conn: c, ctx: ctx}, nil
}

func (b *nmBus) Close() { _ = b.conn.Close() }

func (b *nmBus) props(path dbus.ObjectPath, iface string) (map[string]dbus.Variant, error) {
	var m map[string]dbus.Variant
	err := b.conn.Object(nmDest, path).CallWithContext(b.ctx, "org.freedesktop.DBus.Properties.GetAll", 0, iface).Store(&m)
	return m, err
}

func (b *nmBus) call(path dbus.ObjectPath, method string, out any, args ...any) error {
	call := b.conn.Object(nmDest, path).CallWithContext(b.ctx, method, 0, args...)
	if out == nil {
		return call.Err
	}
	return call.Store(out)
}

type nmDev struct {
	path, ap, active dbus.ObjectPath
	iface            string
	activated        bool
}

// wifiDevice: the activated Wi-Fi device, else the first one.
func (b *nmBus) wifiDevice() (nmDev, bool) {
	var devs []dbus.ObjectPath
	if err := b.call(nmPath, nmIface+".GetDevices", &devs); err != nil {
		return nmDev{}, false
	}
	var first *nmDev
	for _, p := range devs {
		m, err := b.props(p, nmDeviceIface)
		if err != nil {
			continue
		}
		if t, _ := vget[uint32](m, "DeviceType"); t != nmDeviceTypeWifi {
			continue
		}
		d := nmDev{path: p}
		d.iface, _ = vget[string](m, "Interface")
		d.active, _ = vget[dbus.ObjectPath](m, "ActiveConnection")
		st, _ := vget[uint32](m, "State")
		d.activated = st == nmStateActivated
		if w, err := b.props(p, nmWirelessIface); err == nil {
			d.ap, _ = vget[dbus.ObjectPath](w, "ActiveAccessPoint")
		}
		if d.activated {
			return d, true
		}
		if first == nil {
			first = &d
		}
	}
	if first != nil {
		return *first, true
	}
	return nmDev{}, false
}

type nmAP struct {
	ssid, bssid, security string
	freq, strength        int
}

func (b *nmBus) ap(p dbus.ObjectPath) (nmAP, bool) {
	if p == "" || p == "/" {
		return nmAP{}, false
	}
	m, err := b.props(p, nmAPIface)
	if err != nil {
		return nmAP{}, false
	}
	var a nmAP
	ssid, _ := vget[[]byte](m, "Ssid")
	a.ssid = string(ssid)
	a.bssid, _ = vget[string](m, "HwAddress")
	f, _ := vget[uint32](m, "Frequency")
	s, _ := vget[byte](m, "Strength")
	fl, _ := vget[uint32](m, "Flags")
	wpa, _ := vget[uint32](m, "WpaFlags")
	rsn, _ := vget[uint32](m, "RsnFlags")
	a.freq, a.strength, a.security = int(f), int(s), apSecurity(fl, wpa, rsn)
	return a, true
}

func nmCurrent(ctx context.Context) (Info, bool) {
	b, err := nmConnect(ctx)
	if err != nil {
		return Info{}, false
	}
	defer b.Close()
	d, ok := b.wifiDevice()
	if !ok {
		return Info{}, false
	}
	info := Info{Iface: d.iface, Signal: measure.None[int]("not connected")}
	if a, ok := b.ap(d.ap); ok && d.activated {
		info.SSID, info.BSSID, info.Security, info.FreqMHz = a.ssid, a.bssid, a.security, a.freq
		info.Channel = parse.FreqToChannel(a.freq)
		info.Band = parse.BandOf(info.Channel, a.freq)
		if a.strength > 0 {
			info.Signal = measure.Est(parse.NMQualityToDBm(a.strength), SrcNM, "NetworkManager signal % mapped to dBm").Via("AccessPoint.Strength")
		}
	}
	// Neighbours from NM's cached scan (no rescan: that blocks for seconds).
	var aps []dbus.ObjectPath
	// An empty list (not even our own AP) means the scan cache is being rebuilt:
	// that is "cannot tell", not "nobody around".
	if err := b.call(d.path, nmWirelessIface+".GetAllAccessPoints", &aps); err == nil && len(aps) > 0 {
		info.Neighbors = []report.Neighbor{}
		for _, p := range aps {
			if p == d.ap {
				continue
			}
			if a, ok := b.ap(p); ok {
				if ch := parse.FreqToChannel(a.freq); ch > 0 {
					info.Neighbors = append(info.Neighbors, report.Neighbor{Channel: ch, SignalDBm: intPtr(parse.NMQualityToDBm(a.strength))})
				}
			}
		}
	}
	return info, true
}

type nmConn struct {
	path dbus.ObjectPath
	p    nmProfile
}

// connections lists saved Wi-Fi profiles; ok is false when NM did not answer.
func (b *nmBus) connections() (out []nmConn, ok bool) {
	var paths []dbus.ObjectPath
	if err := b.call(nmSettingsPath, nmSettingsIface+".ListConnections", &paths); err != nil {
		return nil, false
	}
	for _, p := range paths {
		var s map[string]map[string]dbus.Variant
		if err := b.call(p, nmConnIface+".GetSettings", &s); err != nil {
			continue
		}
		if prof := parseNMSettings(s); prof.Wifi {
			out = append(out, nmConn{p, prof})
		}
	}
	return out, true
}

// resolve finds the profile for a name that may be a connection id or an SSID,
// preferring the connection active on the Wi-Fi device.
func (b *nmBus) resolve(name string) (dbus.ObjectPath, nmProfile, bool) {
	conns, _ := b.connections()
	if d, ok := b.wifiDevice(); ok && d.active != "" && d.active != "/" {
		if m, err := b.props(d.active, nmActiveIface); err == nil {
			if p, ok := vget[dbus.ObjectPath](m, "Connection"); ok {
				for _, c := range conns {
					if c.path == p && (c.p.ID == name || c.p.SSID == name) {
						return c.path, c.p, true
					}
				}
			}
		}
	}
	for _, c := range conns {
		if c.p.ID == name {
			return c.path, c.p, true
		}
	}
	for _, c := range conns {
		if c.p.SSID == name {
			return c.path, c.p, true
		}
	}
	return "", nmProfile{}, false
}

// ── nl80211 ─────────────────────────────────────────────────────────

func withNL[T any](ctx context.Context, iface string, f func(*nl.Client, *nl.Interface) (T, error)) (T, error) {
	var zero T
	c, err := nl.New()
	if err != nil {
		return zero, err
	}
	defer c.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	}
	ifs, err := c.Interfaces()
	if err != nil {
		return zero, err
	}
	for _, ifi := range ifs {
		if ifi.Name != "" && (iface == "" && ifi.Type == nl.InterfaceTypeStation || ifi.Name == iface) {
			return f(c, ifi)
		}
	}
	return zero, os.ErrNotExist
}

func nlStation(ctx context.Context, iface string) (*nl.StationInfo, bool) {
	st, err := withNL(ctx, iface, func(c *nl.Client, ifi *nl.Interface) ([]*nl.StationInfo, error) { return c.StationInfo(ifi) })
	if err != nil || len(st) == 0 {
		return nil, false
	}
	return st[0], true
}

func nlSurvey(ctx context.Context, iface string) ([]*nl.SurveyInfo, error) {
	return withNL(ctx, iface, func(c *nl.Client, ifi *nl.Interface) ([]*nl.SurveyInfo, error) { return c.SurveyInfo(ifi) })
}

// nlCurrent works without NetworkManager (iwd, wpa_supplicant only).
func nlCurrent(ctx context.Context) Info {
	type res struct {
		ifi *nl.Interface
		bss *nl.BSS
		aps []*nl.BSS
	}
	r, err := withNL(ctx, "", func(c *nl.Client, ifi *nl.Interface) (res, error) {
		bss, _ := c.BSS(ifi)
		aps, _ := c.AccessPoints(ifi)
		return res{ifi, bss, aps}, nil
	})
	if err != nil {
		return iwCurrent(ctx)
	}
	info := Info{Iface: r.ifi.Name}
	if r.bss != nil && r.bss.Status == nl.BSSStatusAssociated {
		info.SSID, info.BSSID, info.FreqMHz = r.bss.SSID, r.bss.BSSID.String(), r.bss.Frequency
	} else if r.bss != nil && r.bss.SSID != "" {
		info.SSID, info.BSSID, info.FreqMHz = r.bss.SSID, r.bss.BSSID.String(), r.bss.Frequency
	}
	info.Channel = parse.FreqToChannel(info.FreqMHz)
	info.Band = parse.BandOf(info.Channel, info.FreqMHz)
	if r.aps != nil {
		info.Neighbors = []report.Neighbor{}
		for _, a := range r.aps {
			if r.bss != nil && slices.Equal(a.BSSID, r.bss.BSSID) {
				continue
			}
			if ch := parse.FreqToChannel(a.Frequency); ch > 0 {
				n := report.Neighbor{Channel: ch}
				if a.Signal != 0 {
					n.SignalDBm = intPtr(int(a.Signal / 100))
				}
				info.Neighbors = append(info.Neighbors, n)
			}
		}
	}
	return info
}

func iwCurrent(ctx context.Context) Info {
	for _, iface := range wirelessIfaces() {
		l := parse.ParseIwLink(execx.Run(ctx, toolTimeout, "iw", "dev", iface, "link"))
		info := Info{Iface: iface, SSID: l.SSID}
		if l.FreqMHz != nil {
			info.FreqMHz = *l.FreqMHz
			info.Channel = parse.FreqToChannel(*l.FreqMHz)
			info.Band = parse.BandOf(info.Channel, info.FreqMHz)
		}
		info.Radio = l.Bitrate
		return info
	}
	return Info{}
}

func wirelessIfaces() []string {
	b, err := os.ReadFile("/proc/net/wireless")
	if err != nil {
		return nil
	}
	var names []string
	for n := range parse.ProcNetWireless(string(b)) {
		names = append(names, n)
	}
	if len(names) == 0 {
		ents, _ := os.ReadDir("/sys/class/net")
		for _, e := range ents {
			if _, err := os.Stat("/sys/class/net/" + e.Name() + "/wireless"); err == nil {
				names = append(names, e.Name())
			}
		}
	}
	slices.Sort(names)
	return names
}

// ── nmcli fallback (NM present but D-Bus unreachable, e.g. sandboxed) ─

func nmcliDevice(ctx context.Context) parse.NmcliDevice {
	var fb parse.NmcliDevice
	for _, d := range parse.NmcliDevices(execx.Run(ctx, toolTimeout, "nmcli", "-t", "-f", "DEVICE,TYPE,STATE,CONNECTION", "device")) {
		if d.Type != "wifi" {
			continue
		}
		if d.State == "connected" {
			return d
		}
		if fb.Device == "" {
			fb = parse.NmcliDevice{Device: d.Device, Type: d.Type}
		}
	}
	return fb
}

func nmcliCurrent(ctx context.Context) (Info, bool) {
	if !execx.Has("nmcli") {
		return Info{}, false
	}
	dev := nmcliDevice(ctx)
	scan := parse.NmcliWifiList(execx.Run(ctx, toolTimeout, "nmcli", "-t", "-f",
		"IN-USE,SSID,SIGNAL,CHAN,FREQ,SECURITY,BSSID", "device", "wifi", "list", "--rescan", "no"))
	if dev.Device == "" && len(scan) == 0 {
		return Info{}, false
	}
	info := Info{Iface: dev.Device, Signal: measure.None[int]("not connected")}
	neighbors := []report.Neighbor{}
	for _, e := range scan {
		if e.InUse {
			info.SSID, info.Security, info.BSSID = e.SSID, e.Security, e.BSSID
			if e.FreqMHz != nil {
				info.FreqMHz = *e.FreqMHz
			}
			if e.Channel != nil {
				info.Channel = *e.Channel
			} else {
				info.Channel = parse.FreqToChannel(info.FreqMHz)
			}
			info.Band = parse.BandOf(info.Channel, info.FreqMHz)
			if e.SignalPct != nil && *e.SignalPct > 0 {
				info.Signal = measure.Est(parse.NMQualityToDBm(*e.SignalPct), SrcNmcli, "NetworkManager signal % mapped to dBm").Via("dev wifi list")
			}
			continue
		}
		if e.Channel == nil || *e.Channel == 0 {
			continue
		}
		n := report.Neighbor{Channel: *e.Channel}
		if e.SignalPct != nil {
			n.SignalDBm = intPtr(parse.NMQualityToDBm(*e.SignalPct))
		}
		neighbors = append(neighbors, n)
	}
	if len(scan) > 0 {
		info.Neighbors = neighbors
	}
	return info, true
}

func nmcliGet(ctx context.Context, secret bool, field, conn string) string {
	args := []string{"-g", field, "connection", "show", "id", conn}
	if secret {
		args = append([]string{"-s"}, args...)
	}
	return parse.NmcliValue(execx.Run(ctx, toolTimeout, "nmcli", args...))
}

func nmcliConnections(ctx context.Context) []string {
	return parse.NmcliWifiConnections(execx.Run(ctx, toolTimeout, "nmcli", "-t", "-f", "NAME,TYPE", "connection", "show"))
}

func nmcliResolve(ctx context.Context, name string) string {
	if d := nmcliDevice(ctx); d.Connection != "" {
		if d.Connection == name || nmcliGet(ctx, false, "802-11-wireless.ssid", d.Connection) == name {
			return d.Connection
		}
	}
	conns := nmcliConnections(ctx)
	if slices.Contains(conns, name) {
		return name
	}
	for _, c := range conns {
		if nmcliGet(ctx, false, "802-11-wireless.ssid", c) == name {
			return c
		}
	}
	return ""
}

// ── Secrets, security, saved profiles ──────────────────────────────

func password(ctx context.Context, name string) (string, error) {
	if b, err := nmConnect(ctx); err == nil {
		defer b.Close()
		if path, _, ok := b.resolve(name); ok {
			var s map[string]map[string]dbus.Variant
			err := b.call(path, nmConnIface+".GetSecrets", &s, "802-11-wireless-security")
			switch {
			case err == nil:
				return secretFrom(s), nil
			case isDenied(err):
				return "", ErrDenied
			case isNoSecrets(err):
				return "", nil
			}
		} else if _, ok := b.wifiDevice(); ok {
			return "", nil // NM answers and has no such profile
		}
	}
	conn := nmcliResolve(ctx, name)
	if conn == "" {
		return "", nil
	}
	if psk := nmcliGet(ctx, true, "802-11-wireless-security.psk", conn); psk != "" {
		return psk, nil
	}
	return nmcliGet(ctx, true, "802-11-wireless-security.wep-key0", conn), nil
}

func security(ctx context.Context, name string) string {
	if b, err := nmConnect(ctx); err == nil {
		defer b.Close()
		if _, p, ok := b.resolve(name); ok {
			return parse.KeyMgmtSecurity(p.KeyMgmt)
		}
		if _, ok := b.wifiDevice(); ok {
			return ""
		}
	}
	if conn := nmcliResolve(ctx, name); conn != "" {
		return parse.KeyMgmtSecurity(nmcliGet(ctx, false, "802-11-wireless-security.key-mgmt", conn))
	}
	return ""
}

func saved(ctx context.Context) ([]Saved, error) {
	if b, err := nmConnect(ctx); err == nil {
		defer b.Close()
		if conns, ok := b.connections(); ok {
			out := []Saved{}
			for _, c := range conns {
				out = append(out, Saved{Name: c.p.ID, Security: parse.KeyMgmtSecurity(c.p.KeyMgmt)})
			}
			return out, nil
		}
	}
	out := []Saved{}
	for _, n := range nmcliConnections(ctx) {
		out = append(out, Saved{Name: n})
	}
	return out, nil
}

// ── Radio counters ─────────────────────────────────────────────────

func surveyFromNL(ss []*nl.SurveyInfo, freq int) *parse.Survey {
	for _, s := range ss {
		if freq > 0 && s.Frequency != freq || freq <= 0 && !s.InUse {
			continue
		}
		if s.ChannelTimeActive == 0 && s.ChannelTime == 0 {
			return nil
		}
		active := s.ChannelTimeActive
		if active == 0 {
			active = s.ChannelTime
		}
		ms := func(d time.Duration) *int64 { v := d.Milliseconds(); return &v }
		out := &parse.Survey{FreqMHz: s.Frequency, ActiveMs: ms(active), BusyMs: ms(s.ChannelTimeBusy),
			RxMs: ms(s.ChannelTimeRx), TxMs: ms(s.ChannelTimeTx)}
		if s.Noise < 0 {
			out.NoiseDBm = intPtr(s.Noise)
		}
		return out
	}
	return nil
}

func channelBusy(ctx context.Context, iface string, freq int) measure.M[float64] {
	if iface == "" {
		return measure.NoneAs[float64](measure.Unsupported, "no Wi-Fi interface")
	}
	if ss, err := nlSurvey(ctx, iface); err == nil {
		if a := surveyFromNL(ss, freq); a != nil {
			if sleepCtx(ctx, ChannelBusyWindow) != nil {
				return measure.NoneAs[float64](measure.Timeout, "cancelled")
			}
			var b *parse.Survey
			if ss2, err := nlSurvey(ctx, iface); err == nil {
				b = surveyFromNL(ss2, freq)
			}
			return busyFromSurveys(a, b, SrcNL80211, "SurveyInfo", ChannelBusyWindow)
		}
	}
	read := func() *parse.Survey {
		return parse.IwSurveyDump(execx.Run(ctx, toolTimeout, "iw", "dev", iface, "survey", "dump"), freq)
	}
	a := read()
	if a == nil {
		return measure.NoneAs[float64](measure.Unsupported, "the driver gives no survey data")
	}
	if sleepCtx(ctx, ChannelBusyWindow) != nil {
		return measure.NoneAs[float64](measure.Timeout, "cancelled")
	}
	return busyFromSurveys(a, read(), SrcIw, "iw survey dump", ChannelBusyWindow)
}

func stationFromNL(s *nl.StationInfo) parse.Station {
	i64 := func(v int) *int64 { x := int64(v); return &x }
	return parse.Station{TxPackets: i64(s.TransmittedPackets), TxRetries: i64(s.TransmitRetries),
		TxFailed: i64(s.TransmitFailed), RxPackets: i64(s.ReceivedPackets)}
}

func retryRate(ctx context.Context, iface string, window time.Duration) measure.M[float64] {
	if iface == "" {
		return measure.NoneAs[float64](measure.Unsupported, "no Wi-Fi interface")
	}
	if window <= 0 {
		window = 1500 * time.Millisecond
	}
	if a, ok := nlStation(ctx, iface); ok {
		if sleepCtx(ctx, window) != nil {
			return measure.NoneAs[float64](measure.Timeout, "cancelled")
		}
		if b, ok := nlStation(ctx, iface); ok {
			return retryFromStations(stationFromNL(a), stationFromNL(b), SrcNL80211, "StationInfo delta "+window.String())
		}
	}
	read := func() *parse.Station {
		return parse.IwStationDump(execx.Run(ctx, toolTimeout, "iw", "dev", iface, "station", "dump"))
	}
	a := read()
	if a == nil {
		return measure.NoneAs[float64](measure.Unsupported, "no station counters (not associated, or no nl80211/iw)")
	}
	if sleepCtx(ctx, window) != nil {
		return measure.NoneAs[float64](measure.Timeout, "cancelled")
	}
	b := read()
	if b == nil {
		return measure.NoneAs[float64](measure.Failed, "station disappeared between reads")
	}
	return retryFromStations(*a, *b, SrcIw, "iw station dump delta "+window.String())
}

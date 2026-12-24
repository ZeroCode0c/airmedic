package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/ZeroCode0c/airmedic/i18n"
	"github.com/ZeroCode0c/airmedic/internal/parse"
	"github.com/ZeroCode0c/airmedic/internal/speedtest"
	"github.com/ZeroCode0c/airmedic/internal/term"
	"github.com/ZeroCode0c/airmedic/internal/wifi"
)

func isOpen(security string) bool {
	switch strings.ToLower(strings.TrimSpace(security)) {
	case "open", "none", "--":
		return true
	}
	return false
}

func (a *App) pass(ctx context.Context, name string, copyIt bool) error {
	sp := a.spinner(false).Start(T("pass.fetching"))
	ssid := name
	if ssid == "" {
		info, err := a.D.WifiCurrent(ctx)
		if err != nil {
			sp.Fail(T("pass.failed"))
			fmt.Fprintln(a.Err, a.SE.Dim("  "+errorText(err)))
			return exitCode(1)
		}
		ssid = info.SSID
	}
	if ssid == "" {
		sp.Fail(T("common.not_connected"))
		fmt.Fprintln(a.Err, a.SE.Dim("  "+T("pass.tip")))
		return exitCode(1)
	}
	sp.SetText(T("pass.fetching_for", "ssid", ssid))
	password, err := a.D.WifiPassword(ctx, ssid)
	if err != nil || password == "" {
		sp.Fail(T("pass.not_found", "ssid", a.SE.Bold(ssid)))
		hint := T("pass.privileges")
		if err != nil {
			hint = errorText(err)
		}
		fmt.Fprintln(a.Err, a.SE.Dim("  "+hint))
		return exitCode(1)
	}
	sp.Stop()
	rows := term.NewRows(a.Out, a.S, T("common.network"), T("common.password"))
	a.println()
	rows.Row(T("common.network"), a.S.Bold(ssid))
	rows.Row(T("common.password"), a.S.Bold(a.S.Green(password)))
	if copyIt {
		a.println()
		if err := a.D.Copy(ctx, password); err != nil {
			a.println(a.S.Yellow("  " + T("pass.copy_failed")))
		} else {
			a.printf("  %s %s\n", a.S.Dim(T("pass.copied")), a.S.Green("✓"))
		}
	}
	a.println()
	return nil
}

func (a *App) qr(ctx context.Context, name string) error {
	sp := a.spinner(false).Start(T("qr.generating"))
	ssid, security := name, ""
	if ssid == "" {
		info, err := a.D.WifiCurrent(ctx)
		if err != nil {
			sp.Fail(T("qr.failed"))
			fmt.Fprintln(a.Err, a.SE.Dim("  "+errorText(err)))
			return exitCode(1)
		}
		ssid, security = info.SSID, info.Security
	}
	if ssid == "" {
		sp.Fail(T("common.not_connected"))
		return exitCode(1)
	}
	if security == "" {
		security = a.D.WifiSecurity(ctx, ssid)
	}
	password, err := a.D.WifiPassword(ctx, ssid)
	// An empty password on a protected network means it could not be read, not an open network.
	if err != nil || (password == "" && security != "" && !isOpen(security)) {
		sp.Fail(T("pass.not_found", "ssid", a.SE.Bold(ssid)))
		hint := T("pass.privileges")
		if err != nil {
			hint = errorText(err)
		}
		fmt.Fprintln(a.Err, a.SE.Dim("  "+hint))
		return exitCode(1)
	}
	code, err := term.QR(parse.WifiQRPayload(ssid, password, security, false), "  ")
	if err != nil {
		sp.Fail(T("qr.failed"))
		fmt.Fprintln(a.Err, a.SE.Dim("  "+errorText(err)))
		return exitCode(1)
	}
	sp.Stop()
	a.println()
	a.printf("  %s %s\n", a.S.Dim(T("common.network")), a.S.Bold(ssid))
	a.printf("  %s\n\n", a.S.Dim(T("qr.scan")))
	a.printf("%s\n", code)
	return nil
}

func (a *App) list(ctx context.Context) error {
	sp := a.spinner(false).Start(T("list.loading"))
	nets, err := a.D.WifiSaved(ctx)
	if err != nil {
		sp.Fail(T("list.failed"))
		fmt.Fprintln(a.Err, a.SE.Dim("  "+errorText(err)))
		return exitCode(1)
	}
	if len(nets) == 0 {
		sp.Warn(T("list.none"))
		return nil
	}
	sp.Stop()
	renderList(a.Out, a.S, nets)
	return nil
}

func renderList(w interface{ Write([]byte) (int, error) }, s term.Style, nets []wifi.Saved) {
	fmt.Fprintf(w, "\n  %s %s\n\n", s.Bold(T("list.title")), s.Dim("("+T("list.count", "n", len(nets))+")"))
	pad := len(strconv.Itoa(len(nets)))
	for i, n := range nets {
		fmt.Fprintf(w, "  %s %s\n", s.Dim(fmt.Sprintf("%*d.", pad, i+1)), n.Name)
	}
	fmt.Fprintln(w)
}

func (a *App) signal(ctx context.Context) error {
	sp := a.spinner(false).Start(T("signal.measuring"))
	info, err := a.D.WifiCurrent(ctx)
	if err != nil {
		sp.Fail(T("signal.failed"))
		fmt.Fprintln(a.Err, a.SE.Dim("  "+errorText(err)))
		return exitCode(1)
	}
	if info.SSID == "" {
		sp.Fail(T("common.not_connected"))
		return exitCode(1)
	}
	sp.Stop()
	renderSignal(a.Out, a.S, info)
	return nil
}

func renderSignal(w interface{ Write([]byte) (int, error) }, s term.Style, info wifi.Info) {
	L := []string{T("common.network"), T("signal.signal"), T("signal.quality"), T("common.channel"),
		T("common.band"), "BSSID", T("common.radio"), T("doctor.noise")}
	rows := term.NewRows(w, s, L...)
	fmt.Fprintln(w)
	rows.Row(L[0], s.Bold(info.SSID))
	if dbm, ok := info.Signal.Get(); ok {
		text := approx(info.Signal, strconv.Itoa(dbm)+" dBm")
		if info.Signal.Kind == "estimated" && info.Signal.Basis != "" {
			text += " " + s.Dim("("+T("measure.estimated", "basis", info.Signal.Basis)+")")
		}
		rows.Row(L[1], text)
	} else {
		rows.Row(L[1], missing(s, info.Signal))
	}
	rows.Row(L[2], signalBar(s, info.Signal))
	if n, ok := info.Noise.Get(); ok {
		rows.Row(L[7], approx(info.Noise, strconv.Itoa(n)+" dBm"))
	}
	if info.Channel > 0 {
		rows.Row(L[3], strconv.Itoa(info.Channel))
	}
	if info.Band != "" {
		rows.Row(L[4], info.Band+" GHz")
	}
	if info.BSSID != "" {
		rows.Row(L[5], info.BSSID)
	}
	if info.Radio != "" {
		rows.Row(L[6], info.Radio)
	}
	fmt.Fprintln(w)
}

func (a *App) speed(ctx context.Context) error {
	a.println()
	sp := a.spinner(false).Start(T("speed.latency"))
	r, err := a.D.Speed(ctx, func(p speedtest.Phase) { sp.SetText(T("speed." + string(p))) })
	if err != nil {
		sp.Fail(T("speed.failed"))
		fmt.Fprintln(a.Err, a.SE.Dim("  "+errorText(err)))
		return exitCode(1)
	}
	sp.Stop()
	L := []string{T("common.latency"), T("common.download"), T("common.upload"), T("doctor.download_latency"), T("doctor.upload_latency")}
	rows := term.NewRows(a.Out, a.S, L...)
	a.printf("  %s\n\n", a.S.Bold(T("speed.title")))
	rows.Row(L[0], colorStats(a.S, r.IdleLatency))
	rows.Row(L[1], a.S.Bold(colorSpeed(a.S, r.Download)))
	rows.Row(L[2], a.S.Bold(colorSpeed(a.S, r.Upload)))
	if r.DownloadLatency.OK() {
		rows.Row(L[3], colorStats(a.S, r.DownloadLatency))
	}
	if r.UploadLatency.OK() {
		rows.Row(L[4], colorStats(a.S, r.UploadLatency))
	}
	a.printf("\n  %s\n\n", a.S.Dim(T("speed.powered")))
	return nil
}

func (a *App) printServers(servers []string) {
	for _, s := range servers {
		provider := a.D.DNSDescribe(s)
		if provider != "" {
			provider = a.S.Dim(" (" + provider + ")")
		}
		a.printf("  %s %s%s\n", a.S.Cyan("●"), s, provider)
	}
}

func (a *App) dnsShow(ctx context.Context) error {
	sp := a.spinner(false).Start(T("dns.reading"))
	servers := a.D.DNSServers(ctx)
	if len(servers) == 0 {
		sp.Warn(T("dns.not_detected"))
		return nil
	}
	sp.Stop()
	a.printf("\n  %s\n\n", a.S.Bold(T("dns.title")))
	a.printServers(servers)
	a.println()
	return nil
}

func (a *App) dnsSet(ctx context.Context, primary, secondary string) error {
	servers, err := a.D.DNSValidate(primary, secondary)
	if err != nil {
		fmt.Fprintln(a.Err, a.SE.Red("  "+errorText(err)))
		return exitCode(2)
	}
	return a.dnsApply(ctx, servers)
}

func (a *App) dnsApply(ctx context.Context, servers []string) error {
	// With Tailscale MagicDNS in front, the Wi-Fi connection's DNS is not what
	// answers most queries: say so instead of reporting a fix that changes nothing.
	for _, cur := range a.D.DNSServers(ctx) {
		if cur == "100.100.100.100" || cur == "fd7a:115c:a1e0::53" {
			fmt.Fprintln(a.Err, a.SE.Yellow("  "+T("dns.tailscale_note")))
			break
		}
	}
	sp := a.spinner(false).Start(T("dns.setting", "servers", strings.Join(servers, ", ")))
	if err := a.D.DNSSet(ctx, servers); err != nil {
		sp.Fail(T("dns.update_failed"))
		fmt.Fprintln(a.Err, a.SE.Dim("  "+T("common.needs_admin")))
		fmt.Fprintln(a.Err, a.SE.Dim("  "+errorText(err)))
		return exitCode(1)
	}
	sp.Succeed(T("dns.updated"))
	a.println()
	a.printServers(servers)
	a.printf("\n  %s\n  %s\n\n", a.S.Dim(T("dns.restart_hint")), a.S.Dim(T("dns.reset_hint")))
	return nil
}

func (a *App) dnsReset(ctx context.Context) error {
	sp := a.spinner(false).Start(T("dns.resetting"))
	if err := a.D.DNSReset(ctx); err != nil {
		sp.Fail(T("dns.update_failed"))
		fmt.Fprintln(a.Err, a.SE.Dim("  "+T("common.needs_admin")))
		fmt.Fprintln(a.Err, a.SE.Dim("  "+errorText(err)))
		return exitCode(1)
	}
	sp.Succeed(T("dns.reset_done"))
	return nil
}

func (a *App) lang(code string, reset bool) error {
	envLang := strings.TrimSpace(os.Getenv("AIRMEDIC_LANG"))
	if reset {
		if err := i18n.ResetLanguage(); err != nil {
			fmt.Fprintln(a.Err, a.SE.Red("  "+err.Error()))
			return exitCode(1)
		}
		c, _ := i18n.Resolve()
		i18n.SetLanguage(c)
		a.println(T("lang.reset_done"))
		if envLang != "" {
			a.println(a.S.Yellow(T("lang.env_wins", "value", envLang)))
		}
		return nil
	}
	if code != "" {
		m := i18n.Match(code)
		if m == "" {
			fmt.Fprintln(a.Err, a.SE.Red(T("lang.unknown", "code", code, "list", strings.Join(i18n.Available(), ", "))))
			return exitCode(2)
		}
		if err := i18n.SaveLanguage(m); err != nil {
			fmt.Fprintln(a.Err, a.SE.Red("  "+err.Error()))
			return exitCode(1)
		}
		i18n.SetLanguage(m)
		a.println(T("lang.saved", "name", i18n.LanguageName(m), "file", i18n.ConfigFile()))
		if envLang != "" && i18n.Match(envLang) != m {
			a.println(a.S.Yellow(T("lang.env_wins", "value", envLang)))
		}
		return nil
	}
	c, origin := i18n.Resolve()
	a.println(T("lang.current", "name", i18n.LanguageName(c), "code", c, "origin", T("lang.origin."+string(origin))))
	var avail []string
	for _, l := range i18n.Available() {
		avail = append(avail, l+" ("+i18n.LanguageName(l)+")")
	}
	a.println(a.S.Dim(T("lang.available", "list", strings.Join(avail, ", "))))
	return nil
}

package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/diag"
	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/report"
	"github.com/ZeroCode0c/airmedic/internal/term"
)

type doctorFlags struct {
	speed, deep, json bool
	compare           string
}

// loadReport reads a saved `doctor --json` report; errors are already printed.
func (a *App) loadReport(file string) (report.Report, error) {
	data, err := a.D.ReadFile(file)
	if err != nil {
		fmt.Fprintln(a.Err, a.SE.Red("  "+T("compare.err.read", "file", file, "error", err.Error())))
		return report.Report{}, exitCode(2)
	}
	r, err := diag.ParseReport(data)
	if err != nil {
		fmt.Fprintf(a.Err, "  %s\n", a.SE.Red(file+": "+errorText(err)))
		return report.Report{}, exitCode(2)
	}
	return r, nil
}

func (a *App) writeJSON(v any) error {
	enc := json.NewEncoder(a.Out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func (a *App) doctor(ctx context.Context, f doctorFlags) error {
	// Read the earlier report first: a typo should not cost a full speed test.
	var before *report.Report
	if f.compare != "" {
		b, err := a.loadReport(f.compare)
		if err != nil {
			return err
		}
		before = &b
	}
	if !f.json {
		a.printf("\n  %s %s\n  %s\n\n", a.S.Bold(a.S.Cyan("airmedic doctor")), a.S.Dim("— "+T("doctor.subtitle")), a.S.Line())
	}
	sp := a.spinner(f.json).Start(T("doctor.phase.wifi"))
	r, err := a.D.Collect(ctx, DoctorOptions{Deep: f.deep, Speed: f.speed, OnPhase: func(p string) {
		key := "doctor.phase." + p
		if !hasKey(key) {
			key = "doctor.phase.network"
		}
		sp.SetText(T(key))
	}})
	if err != nil {
		sp.Fail(T("doctor.failed"))
		if f.json {
			_ = a.writeJSON(map[string]string{"error": err.Error()})
		} else {
			fmt.Fprintln(a.Err, a.SE.Dim("  "+errorText(err)))
		}
		return exitCode(1)
	}
	sp.Stop()

	var cmp *diag.Comparison
	if before != nil {
		c := diag.Compare(*before, r)
		cmp = &c
	}
	if f.json {
		if cmp != nil {
			return a.writeJSON(map[string]any{"report": r, "comparison": cmp})
		}
		return a.writeJSON(r)
	}
	renderDoctor(a.Out, a.S, r)
	if cmp != nil {
		renderComparison(a.Out, a.S, *cmp, filepath.Base(f.compare), before.CreatedAt)
	} else {
		a.printf("  %s\n", a.S.Dim(T("doctor.tip_compare")))
		if !r.Deep {
			a.printf("  %s\n", a.S.Dim(T("doctor.tip_deep")))
		}
		a.println()
	}
	return nil
}

func hasKey(k string) bool { return T(k) != k }

// renderDoctor prints a report: what was measured, how, and what it means.
func renderDoctor(w io.Writer, s term.Style, r report.Report) {
	L := map[string]string{
		"net": T("common.network"), "sec": T("common.security"), "bssid": "BSSID", "radio": T("common.radio"),
		"str": T("doctor.strength"), "noise": T("doctor.noise"), "ch": T("common.channel"), "cong": T("doctor.congestion"),
		"busy": T("doctor.channel_busy"), "retry": T("doctor.retries"), "ip": T("doctor.local_ip"), "gw": T("doctor.gateway"),
		"gwi": T("doctor.router_icmp"), "gwt": T("doctor.router_tcp"), "neti": T("doctor.internet_icmp"), "nett": T("doctor.internet_tcp"),
		"dl": T("common.download"), "ul": T("common.upload"), "idle": T("doctor.idle_latency"),
		"dll": T("doctor.download_latency"), "ull": T("doctor.upload_latency"), "dns": T("doctor.server"),
	}
	labels := make([]string, 0, len(L))
	for _, v := range L {
		labels = append(labels, v)
	}
	for _, d := range r.DNSBench {
		labels = append(labels, dnsBenchLabel(d))
	}
	rows := term.NewRows(w, s, labels...)
	section := func(title string) { fmt.Fprintf(w, "  %s\n", s.Bold(title)) }
	estimatedShown := false
	mark := func(k measure.Kind) {
		if k == measure.Estimated {
			estimatedShown = true
		}
	}
	shown := func(k measure.Kind) bool { return k != measure.Skipped && k != "" }

	wf := r.Wifi
	section(T("doctor.section.connection"))
	if wf.SSID == "" {
		rows.Row(L["net"], s.Yellow(T("common.not_connected")))
	} else {
		rows.Row(L["net"], s.Bold(wf.SSID))
		sec := wf.Security
		if sec == "" {
			sec = s.Dim(T("common.unknown"))
		}
		rows.Row(L["sec"], sec)
		if wf.BSSID != "" {
			rows.Row(L["bssid"], wf.BSSID)
		}
		if wf.Radio != "" {
			rows.Row(L["radio"], wf.Radio)
		}
	}
	fmt.Fprintln(w)

	if wf.SSID != "" {
		section(T("doctor.section.signal"))
		rows.Row(L["str"], colorSignal(s, wf.SignalDBm))
		mark(wf.SignalDBm.Kind)
		if shown(wf.NoiseDBm.Kind) && wf.NoiseDBm.Kind != measure.Unavailable {
			v := missing(s, wf.NoiseDBm)
			if n, ok := wf.NoiseDBm.Get(); ok {
				v = approx(wf.NoiseDBm, strconv.Itoa(n)+" dBm")
			}
			rows.Row(L["noise"], v)
			mark(wf.NoiseDBm.Kind)
		}
		if wf.Channel > 0 {
			ch := strconv.Itoa(wf.Channel)
			if wf.Band != "" {
				ch += s.Dim(" (" + wf.Band + " GHz)")
			}
			rows.Row(L["ch"], ch)
		}
		if c := r.Congestion; c.Level != "" && c.Level != "unknown" {
			text := T("doctor.cong."+c.Level, "n", c.Count)
			if c.Weighted != nil {
				text += s.Dim(" · " + T("doctor.cong.score", "score", num(*c.Weighted)))
			}
			if c.Level == "low" {
				rows.Row(L["cong"], s.Green(text))
			} else {
				rows.Row(L["cong"], s.Yellow(text))
			}
		}
		if shown(wf.ChannelBusyPct.Kind) {
			rows.Row(L["busy"], colorPct(s, wf.ChannelBusyPct, 60))
			mark(wf.ChannelBusyPct.Kind)
		}
		if shown(wf.RetryRatePct.Kind) {
			rows.Row(L["retry"], colorPct(s, wf.RetryRatePct, 15))
			mark(wf.RetryRatePct.Kind)
		}
		fmt.Fprintln(w)
	}

	n := r.Network
	section(T("doctor.section.network"))
	if n.LocalIP != "" {
		rows.Row(L["ip"], n.LocalIP)
	}
	if n.Gateway != "" {
		rows.Row(L["gw"], n.Gateway)
		rows.Row(L["gwi"], colorStats(s, n.GatewayICMP))
		if shown(n.GatewayTCP.Kind) {
			rows.Row(L["gwt"], colorStats(s, n.GatewayTCP))
		}
	}
	rows.Row(L["neti"], colorStats(s, n.InternetICMP))
	if shown(n.InternetTCP.Kind) {
		rows.Row(L["nett"], colorStats(s, n.InternetTCP))
	}
	for _, m := range []measure.Kind{n.GatewayICMP.Kind, n.GatewayTCP.Kind, n.InternetICMP.Kind, n.InternetTCP.Kind} {
		mark(m)
	}
	fmt.Fprintln(w)

	if sp := r.Speed; sp != nil {
		section(T("doctor.section.speed"))
		rows.Row(L["dl"], colorSpeed(s, sp.Download))
		rows.Row(L["ul"], colorSpeed(s, sp.Upload))
		if shown(sp.IdleLatency.Kind) {
			rows.Row(L["idle"], colorStats(s, sp.IdleLatency))
		}
		idle, idleOK := sp.IdleLatency.Get()
		for _, x := range []struct {
			label string
			m     measure.M[measure.Latency]
		}{{L["dll"], sp.DownloadLatency}, {L["ull"], sp.UploadLatency}} {
			if !shown(x.m.Kind) {
				continue
			}
			text := colorStats(s, x.m)
			// Only an increase is bufferbloat; a lower loaded median is noise.
			if l, ok := x.m.Get(); ok && idleOK && idle.Median >= 0 && l.Median > idle.Median {
				text += s.Dim(" · " + T("doctor.added", "ms", num(l.Median-idle.Median)))
			}
			rows.Row(x.label, text)
			mark(x.m.Kind)
		}
		fmt.Fprintln(w)
	}

	section("DNS")
	if len(n.DNS) == 0 {
		rows.Row(L["dns"], s.Dim(T("dns.not_detected")))
	}
	for _, d := range n.DNS {
		v := d.Address
		if d.Provider != "" {
			v += " " + s.Dim("("+d.Provider+")")
		}
		rows.Row(L["dns"], v)
	}
	fmt.Fprintln(w)

	if len(r.DNSBench) > 0 {
		section(T("doctor.section.dns_bench"))
		for _, d := range r.DNSBench {
			v := s.Red(T("doctor.dns_bench_failed"))
			if d.Stats.Median >= 0 {
				v = colorMs(s, d.Stats.Median, T("doctor.dns_bench_row", "median", num(d.Stats.Median), "failures", d.Failures))
			}
			rows.Row(dnsBenchLabel(d), v)
		}
		fmt.Fprintln(w)
	}

	renderFindings(w, s, r.Findings)
	if estimatedShown {
		fmt.Fprintf(w, "  %s\n", s.Dim(T("measure.legend")))
	}
	fmt.Fprintf(w, "  %s\n\n", s.Line())
}

func dnsBenchLabel(d report.DNSBench) string {
	if d.Server == "system" {
		return T("doctor.dns_system")
	}
	if d.Provider != "" {
		return d.Provider + " " + d.Server
	}
	return d.Server
}

var severityOrder = []report.Severity{report.Critical, report.Warn, report.Info}

func severitySymbol(s term.Style, sev report.Severity) string {
	switch sev {
	case report.Critical:
		return s.Red("✖")
	case report.Warn:
		return s.Yellow("⚠")
	}
	return s.Cyan("ℹ")
}

// renderFindings groups findings by severity, each with why, what to do, the
// confidence and the evidence it rests on.
func renderFindings(w io.Writer, s term.Style, fs []report.Finding) {
	fmt.Fprintf(w, "  %s\n", s.Bold(T("doctor.section.findings")))
	if len(fs) == 0 {
		fmt.Fprintf(w, "  %s %s\n\n", s.Green("✓"), s.Dim(T("doctor.no_issues")))
		return
	}
	for _, sev := range severityOrder {
		group := slices.DeleteFunc(slices.Clone(fs), func(f report.Finding) bool { return f.Severity != sev })
		if len(group) == 0 {
			continue
		}
		fmt.Fprintf(w, "  %s %s\n", severitySymbol(s, sev), s.Bold(T("doctor.sev."+string(sev))))
		for _, f := range group {
			renderFinding(w, s, f)
		}
		fmt.Fprintln(w)
	}
}

func renderFinding(w io.Writer, s term.Style, f report.Finding) {
	key := "doctor.f." + f.Code
	title := f.Code
	if hasKey(key) {
		title = tEvidence(key, f.Evidence)
	}
	fmt.Fprintf(w, "    %s\n", s.Bold(title))
	if hasKey(key + ".why") {
		fmt.Fprintf(w, "      %s\n", tEvidence(key+".why", f.Evidence))
	}
	fix := key + ".fix"
	if via, ok := f.Evidence["via"].(string); ok && hasKey(fix+"_"+via) {
		fix += "_" + via
	}
	if hasKey(fix) {
		fmt.Fprintf(w, "      %s %s\n", s.Cyan("→"), tEvidence(fix, f.Evidence))
	}
	meta := T("doctor.confidence", "level", T("doctor.conf."+string(f.Confidence)))
	if ev := evidenceList(f.Evidence); ev != "" {
		meta += " · " + T("doctor.evidence", "list", ev)
	}
	fmt.Fprintf(w, "      %s\n", s.Dim(meta))
}

func evidenceList(ev map[string]any) string {
	keys := make([]string, 0, len(ev))
	for k, v := range ev {
		if v == nil || v == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + evidenceValue(ev[k])
	}
	return strings.Join(parts, ", ")
}

// ── compare ──────────────────────────────────────────────────────────

func fmtMetric(v *float64, unit string) string {
	if v == nil {
		return "—"
	}
	if unit == "" {
		return num(*v)
	}
	return num(*v) + " " + unit
}

func renderComparison(w io.Writer, s term.Style, c diag.Comparison, file, createdAt string) {
	date := createdAt
	if t, err := time.Parse(time.RFC3339Nano, createdAt); err == nil {
		date = t.Local().Format("2006-01-02 15:04")
	}
	fmt.Fprintf(w, "  %s\n", s.Bold(T("compare.title", "file", file, "date", date)))
	for _, warn := range c.Warnings {
		text := warn
		if metric, ok := strings.CutPrefix(warn, "method_changed:"); ok {
			text = T("compare.warn.method_changed", "metric", T("compare.metric."+metric))
		} else if hasKey("compare.warn." + warn) {
			text = T("compare.warn." + warn)
		}
		fmt.Fprintf(w, "  %s %s\n", s.Yellow("⚠"), text)
	}
	fmt.Fprintln(w)

	type row struct{ name, before, after, change string }
	var rows []row
	anyEst, anyNC := false, false
	for _, m := range c.Metrics {
		if m.Before == nil && m.After == nil {
			continue
		}
		name := T("compare.metric." + m.Key)
		change := T("compare.change." + m.Change)
		if m.Delta != nil && m.Change != "unknown" {
			d := num(*m.Delta)
			if *m.Delta > 0 {
				d = "+" + d
			}
			change = d + " · " + change
		}
		switch m.Change {
		case "better":
			change = s.Green(change)
		case "worse":
			change = s.Red(change)
		default:
			change = s.Dim(change)
		}
		if m.Estimated {
			name += " ≈"
			anyEst = true
		}
		if !m.Comparable {
			name += " ≠"
			anyNC = true
		}
		rows = append(rows, row{name, fmtMetric(m.Before, m.Unit), fmtMetric(m.After, m.Unit), change})
	}
	if len(rows) > 0 {
		head := row{T("compare.col.metric"), T("compare.col.before"), T("compare.col.after"), T("compare.col.change")}
		wd := [3]int{}
		for _, r := range append(rows, head) {
			for i, v := range []string{r.name, r.before, r.after} {
				wd[i] = max(wd[i], term.Width(v))
			}
		}
		line := func(r row, style func(string) string) {
			fmt.Fprintf(w, "  %s  %s  %s  %s\n", style(term.Pad(r.name, wd[0])), term.Pad(r.before, wd[1]), term.Pad(r.after, wd[2]), r.change)
		}
		line(head, s.Dim)
		for _, r := range rows {
			line(r, func(x string) string { return x })
		}
		if anyEst {
			fmt.Fprintf(w, "  %s\n", s.Dim(T("compare.estimated")))
		}
		if anyNC {
			fmt.Fprintf(w, "  %s\n", s.Dim(T("compare.not_comparable")))
		}
		fmt.Fprintln(w)
	}

	title := func(f report.Finding) string {
		if hasKey("doctor.f." + f.Code) {
			return tEvidence("doctor.f."+f.Code, f.Evidence)
		}
		return f.Code
	}
	if len(c.New) == 0 && len(c.Resolved) == 0 {
		fmt.Fprintf(w, "  %s\n", s.Dim(T("compare.no_changes")))
	}
	if len(c.New) > 0 {
		fmt.Fprintf(w, "  %s\n", s.Bold(T("compare.new")))
		for _, f := range c.New {
			fmt.Fprintf(w, "    %s %s\n", severitySymbol(s, f.Severity), title(f))
		}
	}
	if len(c.Resolved) > 0 {
		fmt.Fprintf(w, "  %s\n", s.Bold(T("compare.resolved")))
		for _, f := range c.Resolved {
			fmt.Fprintf(w, "    %s %s\n", s.Green("✓"), title(f))
		}
	}
	if len(c.Persisting) > 0 {
		fmt.Fprintf(w, "  %s\n", s.Bold(T("compare.persisting")))
		for _, p := range c.Persisting {
			fmt.Fprintf(w, "    %s %s\n", s.Dim("•"), title(p[1]))
		}
	}
	fmt.Fprintln(w)
}

func (a *App) compareFiles(beforeFile, afterFile string, asJSON bool) error {
	before, err := a.loadReport(beforeFile)
	if err != nil {
		return err
	}
	after, err := a.loadReport(afterFile)
	if err != nil {
		return err
	}
	c := diag.Compare(before, after)
	if asJSON {
		return a.writeJSON(c)
	}
	a.println()
	renderComparison(a.Out, a.S, c, filepath.Base(beforeFile), before.CreatedAt)
	return nil
}

// ── analyze ──────────────────────────────────────────────────────────

func findingKeys(fs []report.Finding) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Code + "/" + string(f.Severity)
	}
	sort.Strings(out)
	return out
}

func (a *App) analyze(file string, asJSON bool) error {
	r, err := a.loadReport(file)
	if err != nil {
		return err
	}
	stored := r.Findings
	if stored == nil {
		stored = []report.Finding{}
	}
	recomputed := diag.Diagnose(r)
	if recomputed == nil {
		recomputed = []report.Finding{}
	}
	changed := !slices.Equal(findingKeys(stored), findingKeys(recomputed))
	r.Findings = recomputed
	if asJSON {
		return a.writeJSON(map[string]any{"report": r, "storedFindings": stored, "changed": changed})
	}
	a.printf("\n  %s %s\n  %s\n\n", a.S.Bold(a.S.Cyan("airmedic analyze")),
		a.S.Dim("— "+T("analyze.title", "date", r.CreatedAt, "version", r.Version, "platform", r.Platform)), a.S.Line())
	renderDoctor(a.Out, a.S, r)
	if !changed {
		a.printf("  %s %s\n\n", a.S.Green("✓"), a.S.Dim(T("analyze.same")))
		return nil
	}
	a.printf("  %s %s\n", a.S.Yellow("⚠"), T("analyze.differs"))
	for _, x := range []struct {
		title string
		fs    []report.Finding
	}{{T("analyze.stored"), stored}, {T("analyze.recomputed"), recomputed}} {
		list := T("analyze.none")
		if len(x.fs) > 0 {
			codes := make([]string, len(x.fs))
			for i, f := range x.fs {
				codes[i] = f.Code
			}
			list = strings.Join(codes, ", ")
		}
		a.printf("    %s %s\n", a.S.Dim(x.title+":"), list)
	}
	a.println()
	return nil
}

// ── explain ──────────────────────────────────────────────────────────

func (a *App) explain(code string) error {
	if code == "" {
		a.printf("\n  %s\n\n", a.S.Bold(T("explain.list_title")))
		width := 0
		for _, c := range diag.Codes {
			width = max(width, len(c))
		}
		for _, c := range diag.Codes {
			a.printf("  %s %s\n", a.S.Cyan(term.Pad(c, width)), leftover.ReplaceAllString(T("doctor.f."+c), "…"))
		}
		a.println()
		return nil
	}
	if !slices.Contains(diag.Codes, code) || !hasKey("doctor.f."+code) {
		fmt.Fprintln(a.Err, a.SE.Red("  "+T("explain.unknown", "code", code)))
		return exitCode(2)
	}
	strip := func(k string) string { return leftover.ReplaceAllString(T(k), "…") }
	a.printf("\n  %s %s\n\n", a.S.Cyan(code), a.S.Bold(strip("doctor.f."+code)))
	a.printf("  %s\n  %s\n\n", a.S.Bold(T("explain.why")), strip("doctor.f."+code+".why"))
	a.printf("  %s\n  %s\n\n", a.S.Bold(T("explain.fix")), strip("doctor.f."+code+".fix"))
	return nil
}

// ── capabilities ─────────────────────────────────────────────────────

func (a *App) capabilities(ctx context.Context, asJSON bool) error {
	sp := a.spinner(asJSON).Start(T("capabilities.probing"))
	r, err := a.D.Collect(ctx, DoctorOptions{})
	if err != nil {
		sp.Fail(T("capabilities.failed"))
		fmt.Fprintln(a.Err, a.SE.Dim("  "+errorText(err)))
		return exitCode(1)
	}
	sp.Stop()
	caps := diag.Capabilities(r)
	if asJSON {
		return a.writeJSON(map[string]any{"platform": r.Platform, "capabilities": caps})
	}
	renderCapabilities(a.Out, a.S, r.Platform, caps)
	return nil
}

func renderCapabilities(w io.Writer, s term.Style, platform string, caps []diag.Capability) {
	fmt.Fprintf(w, "\n  %s %s\n\n", s.Bold(T("capabilities.title")), s.Dim("("+platform+")"))
	names := make([]string, len(caps))
	kinds := make([]string, len(caps))
	wn, wk := 0, 0
	for i, c := range caps {
		names[i] = T("capabilities.name." + c.Name)
		kinds[i] = T("measure.kind." + string(c.Kind))
		wn, wk = max(wn, term.Width(names[i])), max(wk, term.Width(kinds[i]))
	}
	for i, c := range caps {
		color := s.Red
		switch c.Kind {
		case measure.Measured:
			color = s.Green
		case measure.Estimated:
			color = s.Yellow
		case measure.Skipped:
			color = s.Dim
		}
		detail := c.Reason
		if c.Kind == measure.Measured || c.Kind == measure.Estimated {
			detail = strings.Trim(c.Source+" · "+c.Method, " ·")
		}
		fmt.Fprintf(w, "  %s  %s  %s\n", term.Pad(names[i], wn), color(term.Pad(kinds[i], wk)), s.Dim(detail))
	}
	fmt.Fprintf(w, "\n  %s\n\n", s.Dim(T("capabilities.hint")))
}

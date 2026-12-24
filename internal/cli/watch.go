package cli

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/monitor"
	"github.com/ZeroCode0c/airmedic/internal/term"
	"github.com/ZeroCode0c/airmedic/internal/wifi"
)

func newRowsFor(a *App, labels ...string) *term.Rows { return term.NewRows(a.Out, a.S, labels...) }

// sparkline draws the last width values scaled to their maximum.
func sparkline(s term.Style, data []float64, width int) string {
	if len(data) == 0 {
		return s.Dim(strings.Repeat("░", width))
	}
	if len(data) > width {
		data = data[len(data)-width:]
	}
	top := 1.0
	for _, v := range data {
		top = math.Max(top, v)
	}
	blocks := []rune("▁▂▃▄▅▆▇█")
	var b strings.Builder
	for _, v := range data {
		i := int(math.Floor(math.Max(v, 0) / top * 7))
		b.WriteRune(blocks[min(i, 7)])
	}
	return s.Cyan(b.String())
}

func colorValue(s term.Style, v float64, lo, hi float64, higherIsBetter bool) string {
	t := num(v)
	if higherIsBetter {
		switch {
		case v >= hi:
			return s.Green(t)
		case v >= lo:
			return s.Yellow(t)
		}
		return s.Red(t)
	}
	switch {
	case v <= lo:
		return s.Green(t)
	case v <= hi:
		return s.Yellow(t)
	}
	return s.Red(t)
}

// watchState is what one screen of `watch` shows.
type watchState struct {
	Wifi           *wifi.Info
	DL, UL, Lat    []float64 // last samples (Lat excludes timeouts)
	PeakDL, PeakUL float64
	CurDL, CurUL   float64
	CurLat         float64 // -1 = timeout
	RX, TX         uint64
	Time           time.Time
	Interval       int
}

func (st *watchState) add(p monitor.Point, tot monitor.Totals) {
	push := func(a []float64, v float64) []float64 {
		a = append(a, v)
		if len(a) > 120 {
			a = a[1:]
		}
		return a
	}
	st.CurDL, st.CurUL, st.CurLat = p.BW.DownloadMbps, p.BW.UploadMbps, p.Lat.Ms
	st.DL, st.UL = push(st.DL, st.CurDL), push(st.UL, st.CurUL)
	if st.CurLat >= 0 {
		st.Lat = push(st.Lat, st.CurLat)
	}
	st.PeakDL, st.PeakUL = math.Max(st.PeakDL, st.CurDL), math.Max(st.PeakUL, st.CurUL)
	st.RX, st.TX = tot.Rx, tot.Tx
}

// renderWatch returns the screen lines.
func renderWatch(s term.Style, st watchState) []string {
	L := []string{T("common.network"), T("signal.signal"), T("common.channel"), T("common.download"),
		T("common.upload"), T("common.latency"), T("watch.total_rx"), T("watch.total_tx")}
	w := 0
	for _, l := range L {
		w = max(w, term.Width(l))
	}
	w += 2
	lab := func(l string) string { return s.Dim(term.Pad(l, w)) }
	rule := "  " + s.Dim(strings.Repeat("─", 50))
	lines := []string{"", "  " + s.Bold(s.Cyan("airmedic watch")) + " " + s.Dim("— "+T("watch.subtitle")), rule, ""}
	if wi := st.Wifi; wi != nil && wi.SSID != "" {
		lines = append(lines, "  "+lab(L[0])+s.Bold(wi.SSID), "  "+lab(L[1])+colorSignal(s, wi.Signal))
		if wi.Channel > 0 {
			band := ""
			if wi.Band != "" {
				band = s.Dim(" (" + wi.Band + " GHz)")
			}
			lines = append(lines, fmt.Sprintf("  %s%d%s", lab(L[2]), wi.Channel, band))
		}
		lines = append(lines, "")
	}
	peak := s.Dim(T("watch.peak"))
	lines = append(lines,
		fmt.Sprintf("  %s%s %s  %s %s Mbps", lab(L[3]), colorValue(s, st.CurDL, 10, 50, true), s.Dim("Mbps"), peak, num(st.PeakDL)),
		"  "+lab("")+sparkline(s, st.DL, 30), "",
		fmt.Sprintf("  %s%s %s  %s %s Mbps", lab(L[4]), colorValue(s, st.CurUL, 5, 20, true), s.Dim("Mbps"), peak, num(st.PeakUL)),
		"  "+lab("")+sparkline(s, st.UL, 30), "")
	lat := s.Red(T("common.timeout"))
	if st.CurLat >= 0 {
		lat = colorValue(s, st.CurLat, 30, 80, false) + s.Dim(" ms")
	}
	lines = append(lines, "  "+lab(L[5])+lat, "  "+lab("")+sparkline(s, st.Lat, 30), "",
		"  "+lab(L[6])+monitor.FormatBytes(st.RX), "  "+lab(L[7])+monitor.FormatBytes(st.TX), "", rule,
		"  "+s.Dim(T("watch.footer", "time", st.Time.Format("15:04:05"), "n", st.Interval)), "")
	return lines
}

// RunWatch returns the `watch` command using deps for counters and ping.
func RunWatch(deps monitor.Deps) func(ctx context.Context, a *App, interval time.Duration) error {
	return func(ctx context.Context, a *App, interval time.Duration) error {
		m, err := monitor.New(interval, "1.1.1.1", deps)
		if err != nil {
			fmt.Fprintln(a.Err, a.SE.Red("  "+errorText(err)))
			return exitCode(2)
		}
		var mu sync.Mutex
		st := watchState{Interval: int(interval / time.Second)}
		var wifiAt time.Time
		refreshWifi := func() {
			mu.Lock()
			due := time.Since(wifiAt) >= 10*time.Second // Wi-Fi details change slowly and are slow to read
			if due {
				wifiAt = time.Now()
			}
			mu.Unlock()
			if !due {
				return
			}
			info, err := a.D.WifiCurrent(ctx)
			mu.Lock()
			if err == nil {
				st.Wifi = &info
			} else {
				st.Wifi = nil
			}
			mu.Unlock()
		}
		if a.OutTTY {
			a.printf("\x1b[?25l\x1b[2J\x1b[H")
		}
		a.printf("  %s\n", a.S.Dim(T("watch.starting")))
		m.OnData(func(p monitor.Point, tot monitor.Totals) {
			mu.Lock()
			st.add(p, tot)
			st.Time = time.Now()
			lines := renderWatch(a.S, st)
			mu.Unlock()
			if a.OutTTY { // redraw in place, no full clear: no flicker
				a.printf("\x1b[H%s\x1b[J", strings.Join(lines, "\x1b[K\n")+"\x1b[K")
			} else {
				a.printf("%s\n", strings.Join(lines, "\n"))
			}
			go refreshWifi()
		})
		refreshWifi()
		m.Start(ctx)
		<-ctx.Done()
		m.Stop()
		if a.OutTTY {
			a.printf("\x1b[?25h\x1b[2J\x1b[H")
		}
		a.printf("  %s\n\n", a.S.Dim(T("watch.stopped")))
		return nil
	}
}

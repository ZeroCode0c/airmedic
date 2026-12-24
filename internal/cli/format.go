package cli

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/term"
	"github.com/ZeroCode0c/airmedic/internal/wifi"
)

// num prints a float with at most one decimal and no trailing zeros.
func num(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "—"
	}
	return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64)
}

func qualityLabel(m measure.M[int]) string { return T("signal.q." + string(wifi.QualityOf(m))) }

// missing explains why a measurement has no value: "not supported (no survey data)".
func missing[V any](s term.Style, m measure.M[V]) string {
	kind := m.Kind
	if kind == "" {
		kind = measure.Unavailable
	}
	text := T("measure.kind." + string(kind))
	if strings.HasPrefix(text, "measure.kind.") {
		text = T("measure.kind.unavailable")
	}
	if m.Reason != "" {
		text += " (" + m.Reason + ")"
	}
	return s.Dim(text)
}

// approx marks estimated values with ≈.
func approx[V any](m measure.M[V], text string) string {
	if m.Kind == measure.Estimated {
		return "≈ " + text
	}
	return text
}

func colorSignal(s term.Style, m measure.M[int]) string {
	dbm, ok := m.Get()
	if !ok || dbm >= 0 {
		if !ok {
			return missing(s, m)
		}
		return s.Dim(T("common.unknown"))
	}
	text := approx(m, strconv.Itoa(dbm)+" dBm ("+qualityLabel(m)+")")
	switch {
	case dbm >= -60:
		return s.Green(text)
	case dbm >= -70:
		return s.Yellow(text)
	}
	return s.Red(text)
}

func signalBar(s term.Style, m measure.M[int]) string {
	dbm, ok := m.Get()
	if !ok {
		return s.Dim(strings.Repeat("░", 5) + " " + T("common.unknown"))
	}
	filled := 0
	switch {
	case dbm >= -50:
		filled = 5
	case dbm >= -60:
		filled = 4
	case dbm >= -67:
		filled = 3
	case dbm >= -75:
		filled = 2
	case dbm >= -85:
		filled = 1
	}
	color := s.Red
	if filled >= 4 {
		color = s.Green
	} else if filled >= 3 {
		color = s.Yellow
	}
	return color(strings.Repeat("█", filled)) + s.Dim(strings.Repeat("░", 5-filled)) + " " + color(qualityLabel(m))
}

func colorMs(s term.Style, ms float64, text string) string {
	switch {
	case ms < 0:
		return s.Red(T("common.timeout"))
	case ms <= 30:
		return s.Green(text)
	case ms <= 80:
		return s.Yellow(text)
	}
	return s.Red(text)
}

func colorLatency(s term.Style, ms float64) string { return colorMs(s, ms, num(ms)+" ms") }

// colorStats shows median, jitter and loss of a latency measurement.
func colorStats(s term.Style, m measure.M[measure.Latency]) string {
	l, ok := m.Get()
	if !ok {
		return missing(s, m)
	}
	if l.Median < 0 {
		return s.Red(T("common.timeout"))
	}
	text := T("doctor.latency_stats", "median", num(l.Median), "jitter", num(l.Jitter), "loss", num(l.LossRatio()*100))
	return colorMs(s, l.Median, approx(m, text))
}

func colorSpeed(s term.Style, mbps float64) string {
	text := num(mbps) + " Mbps"
	switch {
	case mbps <= 0:
		return s.Red(T("common.failed"))
	case mbps >= 100:
		return s.Green(text)
	case mbps >= 25:
		return s.Yellow(text)
	}
	return s.Red(text)
}

func colorPct(s term.Style, m measure.M[float64], warnAbove float64) string {
	v, ok := m.Get()
	if !ok {
		return missing(s, m)
	}
	text := approx(m, num(v)+" %")
	if v > warnAbove {
		return s.Yellow(text)
	}
	return s.Green(text)
}

var leftover = regexp.MustCompile(`\{\w+\}`)

// tEvidence translates key with the evidence of a finding as variables; any
// placeholder the evidence does not fill becomes "—" instead of "{name}".
func tEvidence(key string, ev map[string]any) string {
	args := make([]any, 0, len(ev)*2)
	for k, v := range ev {
		args = append(args, k, evidenceValue(v))
	}
	return leftover.ReplaceAllString(T(key, args...), "—")
}

func evidenceValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "—"
	case float64:
		return num(x)
	case float32:
		return num(float64(x))
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		return strconv.FormatBool(x)
	case string:
		if x == "" {
			return "—"
		}
		return x
	}
	return fmt.Sprint(v)
}

// maskPassword keeps the first and last two characters.
func maskPassword(p string) string {
	r := []rune(p)
	if len(r) <= 4 {
		return "****"
	}
	return string(r[:2]) + strings.Repeat("*", len(r)-4) + string(r[len(r)-2:])
}

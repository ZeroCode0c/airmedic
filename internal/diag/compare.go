package diag

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/report"
)

// Errors are i18n keys.
var (
	ErrInvalid = errors.New("compare.err.invalid")
	ErrSchema  = errors.New("compare.err.schema")
)

// MetricDelta is one metric before and after. Before/After/Delta are nil when unknown.
type MetricDelta struct {
	Key       string   `json:"key"`
	Unit      string   `json:"unit"`
	Before    *float64 `json:"before"`
	After     *float64 `json:"after"`
	Delta     *float64 `json:"delta"`
	Change    string   `json:"change"` // better | worse | same | unknown
	Estimated bool     `json:"estimated"`
	// Comparable is false when both sides have a value but were measured differently
	// (another source or method), so the delta may reflect the method, not the network.
	Comparable bool `json:"comparable"`
}

// Comparison is what changed between two reports.
type Comparison struct {
	Warnings   []string            `json:"warnings"`
	Metrics    []MetricDelta       `json:"metrics"`
	New        []report.Finding    `json:"newFindings"`
	Resolved   []report.Finding    `json:"resolvedFindings"`
	Persisting [][2]report.Finding `json:"persistingFindings"` // [before, after]
}

// ParseReport reads a saved `doctor --json` file (a bare report, or the
// {"report": …, "comparison": …} that `doctor --compare --json` writes).
func ParseReport(data []byte) (report.Report, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil || probe == nil {
		return report.Report{}, ErrInvalid
	}
	if inner, ok := probe["report"]; ok {
		if _, hasSchema := probe["schema"]; !hasSchema {
			return ParseReport(inner)
		}
	}
	var schema int
	if raw, ok := probe["schema"]; !ok || json.Unmarshal(raw, &schema) != nil {
		return report.Report{}, ErrSchema
	}
	if schema != report.ReportSchema {
		return report.Report{}, ErrSchema
	}
	var r report.Report
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&r); err != nil {
		return report.Report{}, ErrInvalid
	}
	return r, nil
}

type reading struct {
	value     float64
	ok        bool
	estimated bool
	origin    string // source|method of the measurement(s) behind it; "" for plain numbers
}

func originOf[T any](m measure.M[T]) string { return m.Source + "|" + m.Method }

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func readInt(m measure.M[int]) reading {
	v, ok := m.Get()
	return reading{float64(v), ok, m.Kind == measure.Estimated, originOf(m)}
}

func readFloat(m measure.M[float64]) reading {
	v, ok := m.Get()
	return reading{v, ok && finite(v), m.Kind == measure.Estimated, originOf(m)}
}

// readStat reads a field of a latency measurement; a negative median means no samples.
func readStat(m measure.M[measure.Latency], field func(measure.Latency) float64) reading {
	l := lat(m)
	if l == nil {
		return reading{}
	}
	v := field(*l)
	return reading{v, finite(v) && v >= 0, m.Kind == measure.Estimated, originOf(m)}
}

func firstKnown(rs ...reading) reading {
	for _, r := range rs {
		if r.ok {
			return r
		}
	}
	return reading{}
}

func median(l measure.Latency) float64 { return l.Median }
func jitter(l measure.Latency) float64 { return l.Jitter }

// readSpeed: 0 means the phase failed.
func readSpeed(v float64) reading { return reading{v, v > 0 && finite(v), false, ""} }

func latencyIncrease(s *report.Speed, loaded func(*report.Speed) measure.M[measure.Latency]) reading {
	if s == nil {
		return reading{}
	}
	idle, load := readStat(s.IdleLatency, median), readStat(loaded(s), median)
	if !idle.ok || !load.ok {
		return reading{}
	}
	return reading{load.value - idle.value, true, idle.estimated || load.estimated, idle.origin + "+" + load.origin}
}

type metricDef struct {
	key, unit string
	higher    bool    // higher is better
	threshold float64 // smallest change that counts
	relative  bool    // threshold is a fraction of the before value
	read      func(r *report.Report) reading
}

var metrics = []metricDef{
	{"signal", "dBm", true, 2, false, func(r *report.Report) reading { return readInt(r.Wifi.SignalDBm) }},
	{"noise", "dBm", false, 2, false, func(r *report.Report) reading { return readInt(r.Wifi.NoiseDBm) }},
	{"channel_busy", "%", false, 5, false, func(r *report.Report) reading { return readFloat(r.Wifi.ChannelBusyPct) }},
	{"retry_rate", "%", false, 2, false, func(r *report.Report) reading { return readFloat(r.Wifi.RetryRatePct) }},
	{"congestion", "", false, 0.5, false, func(r *report.Report) reading {
		if w := r.Congestion.Weighted; w != nil && finite(*w) {
			return reading{*w, true, false, ""}
		}
		return reading{}
	}},
	{"gateway_latency", "ms", false, 3, false, func(r *report.Report) reading {
		return firstKnown(readStat(r.Network.GatewayICMP, median), readStat(r.Network.GatewayTCP, median))
	}},
	{"internet_latency", "ms", false, 5, false, func(r *report.Report) reading {
		return firstKnown(readStat(r.Network.InternetICMP, median), readStat(r.Network.InternetTCP, median))
	}},
	{"jitter", "ms", false, 3, false, func(r *report.Report) reading {
		return firstKnown(readStat(r.Network.InternetICMP, jitter), readStat(r.Network.InternetTCP, jitter))
	}},
	{"download", "Mbps", true, 0.1, true, func(r *report.Report) reading {
		if r.Speed == nil {
			return reading{}
		}
		return readSpeed(r.Speed.Download)
	}},
	{"upload", "Mbps", true, 0.1, true, func(r *report.Report) reading {
		if r.Speed == nil {
			return reading{}
		}
		return readSpeed(r.Speed.Upload)
	}},
	{"bufferbloat_down", "ms", false, 10, false, func(r *report.Report) reading {
		return latencyIncrease(r.Speed, func(s *report.Speed) measure.M[measure.Latency] { return s.DownloadLatency })
	}},
	{"bufferbloat_up", "ms", false, 10, false, func(r *report.Report) reading {
		return latencyIncrease(r.Speed, func(s *report.Speed) measure.M[measure.Latency] { return s.UploadLatency })
	}},
	{"dns_best", "ms", false, 5, false, func(r *report.Report) reading {
		best := reading{}
		for _, d := range r.DNSBench {
			if m := d.Stats.Median; m >= 0 && finite(m) && (!best.ok || m < best.value) {
				best = reading{m, true, false, ""}
			}
		}
		return best
	}},
}

// MetricKeys lists the keys Compare reports, in order (i18n: doctor.metric.<key>).
func MetricKeys() []string {
	keys := make([]string, len(metrics))
	for i, m := range metrics {
		keys[i] = m.key
	}
	return keys
}

func ptr(v float64) *float64 { return &v }

func (def metricDef) delta(before, after *report.Report) MetricDelta {
	a, b := def.read(before), def.read(after)
	d := MetricDelta{Key: def.key, Unit: def.unit, Change: "unknown", Estimated: a.estimated || b.estimated, Comparable: true}
	if a.ok {
		d.Before = ptr(a.value)
	}
	if b.ok {
		d.After = ptr(b.value)
	}
	if !a.ok || !b.ok {
		return d
	}
	d.Comparable = a.origin == b.origin
	diff := b.value - a.value
	d.Delta = ptr(math.Round(diff*100) / 100)
	limit := def.threshold
	if def.relative {
		limit = math.Abs(a.value) * def.threshold
	}
	d.Change = "same"
	if diff != 0 && math.Abs(diff) >= limit {
		if (diff > 0) == def.higher {
			d.Change = "better"
		} else {
			d.Change = "worse"
		}
	}
	return d
}

// Compare says what changed from before to after. Findings are matched by code.
func Compare(before, after report.Report) Comparison {
	c := Comparison{Warnings: []string{}, New: []report.Finding{}, Resolved: []report.Finding{}, Persisting: [][2]report.Finding{}}
	if before.Wifi.SSID != after.Wifi.SSID {
		c.Warnings = append(c.Warnings, "different_network")
	} else if a, b := strings.ToLower(before.Wifi.BSSID), strings.ToLower(after.Wifi.BSSID); a != "" && b != "" && a != b {
		c.Warnings = append(c.Warnings, "different_bssid")
	}
	if before.Platform != after.Platform {
		c.Warnings = append(c.Warnings, "different_platform")
	}
	if before.Deep != after.Deep {
		c.Warnings = append(c.Warnings, "shallow_vs_deep")
	}
	for _, def := range metrics {
		d := def.delta(&before, &after)
		if !d.Comparable {
			c.Warnings = append(c.Warnings, "method_changed:"+d.Key)
		}
		c.Metrics = append(c.Metrics, d)
	}

	firstByCode := func(list []report.Finding) (map[string]report.Finding, []string) {
		m := map[string]report.Finding{}
		var order []string
		for _, f := range list {
			if f.Code == "" {
				continue
			}
			if _, seen := m[f.Code]; !seen {
				m[f.Code] = f
				order = append(order, f.Code)
			}
		}
		return m, order
	}
	mapA, orderA := firstByCode(before.Findings)
	mapB, orderB := firstByCode(after.Findings)
	for _, code := range orderB {
		if fa, ok := mapA[code]; ok {
			c.Persisting = append(c.Persisting, [2]report.Finding{fa, mapB[code]})
		} else {
			c.New = append(c.New, mapB[code])
		}
	}
	for _, code := range orderA {
		if _, ok := mapB[code]; !ok {
			c.Resolved = append(c.Resolved, mapA[code])
		}
	}
	return c
}

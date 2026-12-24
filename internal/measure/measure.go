// Package measure is the shared vocabulary between probes (where data comes from)
// and diagnostics (what it means).
package measure

import (
	"encoding/json"
	"math"
	"sort"
	"time"
)

// Kind says how a value was obtained.
type Kind string

const (
	Measured    Kind = "measured"    // straight from the radio or the network
	Estimated   Kind = "estimated"   // derived, e.g. dBm from NetworkManager's percentage
	Unavailable Kind = "unavailable" // no value, cause not classified; Reason says why
	// Why there is no value, when it is known. Two reports whose values come from
	// different statuses or sources are not directly comparable.
	Unsupported Kind = "unsupported" // the driver/OS/backend cannot provide it
	Denied      Kind = "denied"      // insufficient permissions (polkit, Location, root)
	Timeout     Kind = "timeout"     // the target or backend did not answer in time
	Failed      Kind = "failed"      // acquisition error (tool crashed, parse error)
	Skipped     Kind = "skipped"     // not attempted (e.g. --no-speed, not --deep)
)

// M is a value together with how it was obtained. A missing reading is never a
// number: that is how 0 dBm ended up shown as "Excellent".
type M[T any] struct {
	Kind   Kind          `json:"kind"`
	Value  T             `json:"value,omitempty"`
	Source string        `json:"source,omitempty"` // "nl80211", "networkmanager-dbus", "nmcli", "icmp", …
	Basis  string        `json:"basis,omitempty"`  // for Estimated: how it was derived
	Reason string        `json:"reason,omitempty"` // for every kind without a value
	Method string        `json:"method,omitempty"` // how, within the source: "StationInfo", "udp4 echo", "survey delta 1s"
	At     time.Time     `json:"-"`                // when it was taken (serialised as "at" when set)
	Took   time.Duration `json:"-"`                // how long acquisition took (serialised as "tookMs")
}

func Of[T any](v T, source string) M[T] { return M[T]{Kind: Measured, Value: v, Source: source} }
func Est[T any](v T, source, basis string) M[T] {
	return M[T]{Kind: Estimated, Value: v, Source: source, Basis: basis}
}
func None[T any](reason string) M[T] { return M[T]{Kind: Unavailable, Reason: reason} }

// NoneAs is a missing value with a known cause (Unsupported, Denied, Timeout, Failed, Skipped).
func NoneAs[T any](kind Kind, reason string) M[T] { return M[T]{Kind: kind, Reason: reason} }

// Via sets Method; Timed sets At and Took. Both return the modified copy.
func (m M[T]) Via(method string) M[T] { m.Method = method; return m }
func (m M[T]) Timed(at time.Time, took time.Duration) M[T] {
	m.At, m.Took = at, took
	return m
}

// SameOrigin reports whether two measurements were obtained the same way, so that
// comparing them says something about the network and not about the method.
func SameOrigin[T any](a, b M[T]) bool { return a.Source == b.Source && a.Method == b.Method }

// OK reports whether there is a value.
func (m M[T]) OK() bool { return m.Kind == Measured || m.Kind == Estimated }

// Get returns the value and whether there is one.
func (m M[T]) Get() (T, bool) { return m.Value, m.OK() }

// MarshalJSON always writes "value" when there is one, even if it is a zero value.
func (m M[T]) MarshalJSON() ([]byte, error) {
	o := wire[T]{Kind: m.Kind, Source: m.Source, Basis: m.Basis, Reason: m.Reason, Method: m.Method}
	if m.OK() {
		v := m.Value
		o.Value = &v
	}
	if !m.At.IsZero() {
		o.At = m.At.UTC().Format(time.RFC3339Nano)
	}
	if m.Took > 0 {
		o.TookMs = float64(m.Took.Microseconds()) / 1000
	}
	return json.Marshal(o)
}

type wire[T any] struct {
	Kind   Kind    `json:"kind"`
	Value  *T      `json:"value,omitempty"`
	Source string  `json:"source,omitempty"`
	Method string  `json:"method,omitempty"`
	Basis  string  `json:"basis,omitempty"`
	Reason string  `json:"reason,omitempty"`
	At     string  `json:"at,omitempty"`
	TookMs float64 `json:"tookMs,omitempty"`
}

// UnmarshalJSON reads what MarshalJSON writes; an unknown kind becomes Unavailable,
// so reports from newer versions still load.
func (m *M[T]) UnmarshalJSON(data []byte) error {
	var w wire[T]
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	*m = M[T]{Kind: w.Kind, Source: w.Source, Method: w.Method, Basis: w.Basis, Reason: w.Reason}
	switch w.Kind {
	case Measured, Estimated:
		if w.Value == nil {
			m.Kind, m.Reason = Unavailable, "value missing in report"
		} else {
			m.Value = *w.Value
		}
	case Unavailable, Unsupported, Denied, Timeout, Failed, Skipped:
	default:
		m.Kind = Unavailable
	}
	if w.At != "" {
		m.At, _ = time.Parse(time.RFC3339Nano, w.At)
	}
	if w.TookMs > 0 {
		m.Took = time.Duration(w.TookMs * float64(time.Millisecond))
	}
	return nil
}

// Latency holds the samples of one target, in ms.
type Latency struct {
	Samples []float64 `json:"samples"`
	Lost    int       `json:"lost"`
	Median  float64   `json:"median"` // -1 when there are no samples
	P90     float64   `json:"p90"`
	Min     float64   `json:"min"`
	Jitter  float64   `json:"jitter"` // mean |Δ| between consecutive samples
}

// LossRatio is lost / (answered + lost); 1 when nothing was sent.
func (l Latency) LossRatio() float64 {
	total := len(l.Samples) + l.Lost
	if total == 0 {
		return 1
	}
	return float64(l.Lost) / float64(total)
}

// Stats builds Latency from raw samples (negative/NaN samples are dropped).
// p90 is nearest-rank; values are rounded to 0.1 ms.
func Stats(samples []float64, lost int) Latency {
	clean := make([]float64, 0, len(samples))
	for _, s := range samples {
		if s >= 0 && !math.IsNaN(s) && !math.IsInf(s, 0) {
			clean = append(clean, s)
		}
	}
	l := Latency{Samples: clean, Lost: lost, Median: -1, P90: -1, Min: -1, Jitter: -1}
	if len(clean) == 0 {
		l.Samples = []float64{}
		return l
	}
	var jit float64
	for i := 1; i < len(clean); i++ {
		jit += math.Abs(clean[i] - clean[i-1])
	}
	if len(clean) > 1 {
		jit /= float64(len(clean) - 1)
	}
	s := append([]float64(nil), clean...)
	sort.Float64s(s)
	n := len(s)
	med := s[n/2]
	if n%2 == 0 {
		med = (s[n/2-1] + s[n/2]) / 2
	}
	rank := int(math.Ceil(0.9*float64(n))) - 1
	l.Median, l.P90, l.Min, l.Jitter = round1(med), round1(s[rank]), round1(s[0]), round1(jit)
	return l
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

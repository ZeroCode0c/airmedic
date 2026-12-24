// Package monitor samples throughput and latency at a fixed interval. It has no
// platform code: the byte counters and the ping come in through Deps.
package monitor

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/store"
)

// Bytes are cumulative interface counters.
type Bytes struct{ Rx, Tx uint64 }

// Deps are the data sources. GetBytes and Ping are required; Now defaults to time.Now.
type Deps struct {
	GetBytes func(ctx context.Context) (Bytes, error)
	Ping     func(ctx context.Context, host string) float64 // ms, -1 on timeout
	Now      func() time.Time
}

// Point is the latest sample.
type Point struct {
	BW  store.BandwidthPoint `json:"bw"`
	Lat store.LatencyPoint   `json:"lat"`
}

// Totals are the bytes counted since the history began.
type Totals struct{ Rx, Tx uint64 }

// Store is a copy of the monitor's state.
type Store struct {
	Bandwidth []store.BandwidthPoint
	Latency   []store.LatencyPoint
	TotalRx   uint64
	TotalTx   uint64
	StartedAt int64 // Unix ms
}

// Listener gets every sample. It runs on the sampling goroutine: keep it short.
type Listener func(Point, Totals)

// Monitor collects samples. All methods are safe for concurrent use.
type Monitor struct {
	interval time.Duration
	host     string
	deps     Deps

	mu        sync.Mutex
	st        Store
	last      *Bytes
	lastAt    time.Time
	sampling  bool
	listeners map[int]Listener
	nextID    int
	cancel    context.CancelFunc
	done      chan struct{}
}

// ErrInterval is returned for an interval under one second.
var ErrInterval = errors.New("interval must be at least 1s")

// New makes a monitor sampling every interval (≥ 1 s) and pinging pingHost.
func New(interval time.Duration, pingHost string, deps Deps) (*Monitor, error) {
	if interval < time.Second {
		return nil, ErrInterval
	}
	if deps.GetBytes == nil || deps.Ping == nil {
		return nil, errors.New("monitor: GetBytes and Ping are required")
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	m := &Monitor{interval: interval, host: pingHost, deps: deps, listeners: map[int]Listener{}}
	m.st = Store{Bandwidth: []store.BandwidthPoint{}, Latency: []store.LatencyPoint{}, StartedAt: deps.Now().UnixMilli()}
	return m, nil
}

// Load replaces the history (e.g. with store.LoadHistory) before Start.
func (m *Monitor) Load(h store.History) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.Bandwidth = append([]store.BandwidthPoint{}, h.Bandwidth...)
	m.st.Latency = append([]store.LatencyPoint{}, h.Latency...)
	m.st.TotalRx, m.st.TotalTx = h.TotalRx, h.TotalTx
}

// OnData registers a listener and returns its removal.
func (m *Monitor) OnData(fn Listener) func() {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextID
	m.nextID++
	m.listeners[id] = fn
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.listeners, id)
	}
}

// Start reads the counters once (the baseline) and samples every interval until
// ctx ends or Stop. It does not take a sample right away: call Sample for that.
func (m *Monitor) Start(ctx context.Context) {
	if b, err := m.deps.GetBytes(ctx); err == nil {
		m.mu.Lock()
		m.last, m.lastAt = &b, m.deps.Now()
		m.mu.Unlock()
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	m.mu.Lock()
	m.cancel, m.done = cancel, done
	m.mu.Unlock()
	go func() {
		defer close(done)
		t := time.NewTicker(m.interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				go m.Sample(ctx) // Sample skips itself if the previous one is still running
			}
		}
	}()
}

// Stop ends sampling started by Start and waits for the ticker to stop.
func (m *Monitor) Stop() {
	m.mu.Lock()
	cancel, done := m.cancel, m.done
	m.cancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// Sample takes one sample. Overlapping calls return at once (a slow ping must
// not pile up). The first sample after New only sets the baseline.
func (m *Monitor) Sample(ctx context.Context) {
	m.mu.Lock()
	if m.sampling {
		m.mu.Unlock()
		return
	}
	m.sampling = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.sampling = false
		m.mu.Unlock()
	}()

	var (
		bytes Bytes
		berr  error
		ms    float64
		wg    sync.WaitGroup
	)
	wg.Add(2)
	go func() { defer wg.Done(); bytes, berr = m.deps.GetBytes(ctx) }()
	go func() { defer wg.Done(); ms = m.deps.Ping(ctx, m.host) }()
	wg.Wait()
	if berr != nil {
		return // keep the old baseline: no bogus spike when the counters come back
	}
	now := m.deps.Now()

	m.mu.Lock()
	var pt *Point
	if m.last != nil {
		elapsed := now.Sub(m.lastAt).Seconds()
		var rx, tx uint64
		// A counter that went backwards was reset (interface restarted): count nothing.
		if bytes.Rx >= m.last.Rx {
			rx = bytes.Rx - m.last.Rx
		}
		if bytes.Tx >= m.last.Tx {
			tx = bytes.Tx - m.last.Tx
		}
		if elapsed > 0 {
			ts := now.UnixMilli()
			p := Point{
				BW: store.BandwidthPoint{
					Timestamp:    ts,
					DownloadMbps: round2(float64(rx) * 8 / elapsed / 1e6),
					UploadMbps:   round2(float64(tx) * 8 / elapsed / 1e6),
				},
				Lat: store.LatencyPoint{Timestamp: ts, Ms: ms},
			}
			m.st.Bandwidth = append(m.st.Bandwidth, p.BW)
			m.st.Latency = append(m.st.Latency, p.Lat)
			m.st.TotalRx += rx
			m.st.TotalTx += tx
			if len(m.st.Bandwidth)%500 == 0 || len(m.st.Bandwidth) > store.HardCap {
				m.st.Bandwidth = store.TrimPoints(m.st.Bandwidth, now)
				m.st.Latency = store.TrimPoints(m.st.Latency, now)
			}
			pt = &p
		}
	}
	b := bytes
	m.last, m.lastAt = &b, now
	totals := Totals{Rx: m.st.TotalRx, Tx: m.st.TotalTx}
	ls := make([]Listener, 0, len(m.listeners))
	for _, l := range m.listeners {
		ls = append(ls, l)
	}
	m.mu.Unlock()

	if pt == nil {
		return
	}
	for _, l := range ls {
		func() {
			defer func() { _ = recover() }() // a broken listener must not stop sampling
			l(*pt, totals)
		}()
	}
}

// Snapshot copies the whole state.
func (m *Monitor) Snapshot() Store {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.st
	s.Bandwidth = append([]store.BandwidthPoint{}, m.st.Bandwidth...)
	s.Latency = append([]store.LatencyPoint{}, m.st.Latency...)
	return s
}

// Recent copies at most the n newest points of each series, plus totals.
func (m *Monitor) Recent(n int) Store {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.st
	s.Bandwidth = append([]store.BandwidthPoint{}, tail(m.st.Bandwidth, n)...)
	s.Latency = append([]store.LatencyPoint{}, tail(m.st.Latency, n)...)
	return s
}

// Since copies the points newer than cutoff (Unix ms), plus totals.
func (m *Monitor) Since(cutoff int64) Store {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.st
	s.Bandwidth = []store.BandwidthPoint{}
	for _, p := range m.st.Bandwidth {
		if p.Timestamp > cutoff {
			s.Bandwidth = append(s.Bandwidth, p)
		}
	}
	s.Latency = []store.LatencyPoint{}
	for _, p := range m.st.Latency {
		if p.Timestamp > cutoff {
			s.Latency = append(s.Latency, p)
		}
	}
	return s
}

// History is the state in the shape store.SaveHistory takes.
func (m *Monitor) History() store.History {
	s := m.Snapshot()
	return store.History{Bandwidth: s.Bandwidth, Latency: s.Latency, TotalRx: s.TotalRx, TotalTx: s.TotalTx}
}

// Now is the monitor's clock (injected in tests).
func (m *Monitor) Now() time.Time { return m.deps.Now() }

func tail[T any](s []T, n int) []T {
	if n >= 0 && len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

// FormatBytes prints a byte count like the dashboard expects ("1.5 MB").
func FormatBytes(b uint64) string {
	f := float64(b)
	switch {
	case b < 1024:
		return fmt.Sprintf("%d B", b)
	case f < 1024*1024:
		return fmt.Sprintf("%.1f KB", f/1024)
	case f < 1024*1024*1024:
		return fmt.Sprintf("%.1f MB", f/(1024*1024))
	default:
		return fmt.Sprintf("%.2f GB", f/(1024*1024*1024))
	}
}

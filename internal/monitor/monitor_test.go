package monitor

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/store"
)

type fake struct {
	mu   sync.Mutex
	seq  []Bytes
	i    int
	now  time.Time
	ping func(ctx context.Context) float64
}

func (f *fake) deps() Deps {
	return Deps{
		GetBytes: func(context.Context) (Bytes, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			b := f.seq[min(f.i, len(f.seq)-1)]
			f.i++
			return b, nil
		},
		Ping: func(ctx context.Context, _ string) float64 {
			if f.ping != nil {
				return f.ping(ctx)
			}
			return 12
		},
		Now: func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.now = f.now.Add(time.Second)
			return f.now
		},
	}
}

func newFake(t *testing.T, seq ...Bytes) (*Monitor, *fake) {
	f := &fake{seq: seq, now: time.UnixMilli(1_000_000)}
	m, err := New(5*time.Second, "x", f.deps())
	if err != nil {
		t.Fatal(err)
	}
	return m, f
}

func baseline(m *Monitor) {
	m.Start(context.Background())
	m.Stop()
}

func TestMbpsFromDeltas(t *testing.T) {
	m, _ := newFake(t, Bytes{0, 0}, Bytes{1_250_000, 125_000})
	var got []Point
	m.OnData(func(p Point, _ Totals) { got = append(got, p) })
	baseline(m)
	m.Sample(context.Background())
	s := m.Snapshot()
	if len(s.Bandwidth) != 1 || s.Bandwidth[0].DownloadMbps != 10 || s.Bandwidth[0].UploadMbps != 1 {
		t.Fatalf("%+v", s.Bandwidth)
	}
	if s.TotalRx != 1_250_000 || len(got) != 1 || got[0].Lat.Ms != 12 {
		t.Fatalf("totals %d, listener %v", s.TotalRx, got)
	}
}

func TestCounterResetCountsZero(t *testing.T) {
	m, _ := newFake(t, Bytes{5_000_000, 5_000_000}, Bytes{100, 100})
	baseline(m)
	m.Sample(context.Background())
	bw := m.Snapshot().Bandwidth[0]
	if bw.DownloadMbps != 0 || bw.UploadMbps != 0 {
		t.Fatalf("reset gave %+v", bw)
	}
}

func TestOverlappingSamplesSkipped(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	m, f := newFake(t, Bytes{0, 0})
	f.ping = func(context.Context) float64 { close(started); <-release; return 5 }
	baseline(m)
	done := make(chan struct{})
	go func() { m.Sample(context.Background()); close(done) }()
	<-started
	m.Sample(context.Background()) // returns at once
	close(release)
	<-done
	if n := len(m.Snapshot().Bandwidth); n != 1 {
		t.Fatalf("want 1 sample, got %d", n)
	}
}

func TestFirstSampleOnlySetsBaseline(t *testing.T) {
	m, _ := newFake(t, Bytes{0, 0}, Bytes{1000, 1000})
	m.Sample(context.Background()) // no Start: no baseline yet
	if n := len(m.Snapshot().Bandwidth); n != 0 {
		t.Fatalf("got %d points", n)
	}
	m.Sample(context.Background())
	if n := len(m.Snapshot().Bandwidth); n != 1 {
		t.Fatalf("got %d points", n)
	}
}

func TestCounterErrorKeepsBaseline(t *testing.T) {
	calls := 0
	now := time.UnixMilli(0)
	m, _ := New(time.Second, "x", Deps{
		GetBytes: func(context.Context) (Bytes, error) {
			calls++
			if calls == 2 {
				return Bytes{}, errors.New("gone")
			}
			return Bytes{uint64(calls) * 1000, 0}, nil
		},
		Ping: func(context.Context, string) float64 { return 1 },
		Now:  func() time.Time { now = now.Add(time.Second); return now },
	})
	baseline(m)
	m.Sample(context.Background()) // error: nothing
	m.Sample(context.Background())
	s := m.Snapshot()
	if len(s.Bandwidth) != 1 || s.TotalRx != 2000 {
		t.Fatalf("%+v", s)
	}
}

func TestIntervalValidation(t *testing.T) {
	d := Deps{GetBytes: func(context.Context) (Bytes, error) { return Bytes{}, nil }, Ping: func(context.Context, string) float64 { return 0 }}
	for _, iv := range []time.Duration{0, -time.Second, time.Millisecond, 999 * time.Millisecond} {
		if _, err := New(iv, "x", d); !errors.Is(err, ErrInterval) {
			t.Errorf("interval %v accepted (was a 1 ms busy loop)", iv)
		}
	}
	if _, err := New(time.Second, "x", Deps{}); err == nil {
		t.Error("missing deps accepted")
	}
}

func TestBrokenListenerDoesNotStopSampling(t *testing.T) {
	m, _ := newFake(t, Bytes{0, 0}, Bytes{1, 1}, Bytes{2, 2})
	var good atomic.Int32
	m.OnData(func(Point, Totals) { panic("boom") })
	off := m.OnData(func(Point, Totals) { good.Add(1) })
	baseline(m)
	m.Sample(context.Background())
	off()
	m.Sample(context.Background())
	if good.Load() != 1 || len(m.Snapshot().Bandwidth) != 2 {
		t.Fatalf("good=%d", good.Load())
	}
}

func TestStartTicks(t *testing.T) {
	var n atomic.Int64
	m, err := New(time.Second, "x", Deps{
		GetBytes: func(context.Context) (Bytes, error) { return Bytes{uint64(n.Add(1)), 0}, nil },
		Ping:     func(context.Context, string) float64 { return 1 },
	})
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan struct{}, 1)
	m.OnData(func(Point, Totals) {
		select {
		case got <- struct{}{}:
		default:
		}
	})
	m.Start(context.Background())
	defer m.Stop()
	select {
	case <-got:
	case <-time.After(3 * time.Second):
		t.Fatal("no tick")
	}
}

func TestRecentSinceLoad(t *testing.T) {
	m, _ := newFake(t, Bytes{})
	var h store.History
	for i := int64(1); i <= 10; i++ {
		h.Bandwidth = append(h.Bandwidth, store.BandwidthPoint{Timestamp: i})
		h.Latency = append(h.Latency, store.LatencyPoint{Timestamp: i})
	}
	h.TotalRx = 7
	m.Load(h)
	if r := m.Recent(3); len(r.Bandwidth) != 3 || r.Bandwidth[0].Timestamp != 8 || r.TotalRx != 7 {
		t.Fatalf("%+v", r)
	}
	if s := m.Since(6); len(s.Latency) != 4 {
		t.Fatalf("%+v", s)
	}
	h.Bandwidth[0].Timestamp = 99 // Load copied
	if m.Snapshot().Bandwidth[0].Timestamp != 1 {
		t.Fatal("aliasing")
	}
}

func TestFormatBytes(t *testing.T) {
	for in, want := range map[uint64]string{0: "0 B", 1023: "1023 B", 1536: "1.5 KB", 5 << 20: "5.0 MB", 3 << 30: "3.00 GB"} {
		if got := FormatBytes(in); got != want {
			t.Errorf("%d: %q want %q", in, got, want)
		}
	}
}

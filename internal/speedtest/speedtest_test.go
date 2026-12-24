package speedtest

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/measure"
)

func TestMath(t *testing.T) {
	if Mbps(1_250_000, 1000) != 10 || Mbps(100, 0) != 0 {
		t.Fatal()
	}
	if Median([]float64{5, 1, 3}) != 3 || Median([]float64{4, 1, 3, 2}) != 2.5 || Median(nil) != -1 {
		t.Fatal()
	}
}

func tcpTarget(t *testing.T) (string, int) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	return "127.0.0.1", ln.Addr().(*net.TCPAddr).Port
}

func testClient(t *testing.T, h http.Handler) *Client {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New(srv.URL)
	c.HTTP = srv.Client()
	c.ProbeHost, c.ProbePort = tcpTarget(t)
	c.DownloadBytes, c.UploadBytes = 2_000_000, 500_000
	c.DownloadMax = 2 * time.Second
	c.LoadInterval = 5 * time.Millisecond
	c.IdleSamples = 3
	return c
}

func handler(uploads *atomic.Int64) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/__down", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
		chunk := make([]byte, 64<<10)
		for n > 0 {
			k := min(n, len(chunk))
			if _, err := w.Write(chunk[:k]); err != nil {
				return
			}
			n -= k
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(time.Millisecond)
		}
	})
	mux.HandleFunc("/__up", func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		uploads.Add(n)
	})
	return mux
}

func TestRunMeasuresAndSamplesUnderLoad(t *testing.T) {
	var up atomic.Int64
	c := testClient(t, handler(&up))
	var phases []Phase
	s, err := c.Run(context.Background(), func(p Phase) { phases = append(phases, p) })
	if err != nil {
		t.Fatal(err)
	}
	if s.Download <= 0 || s.Upload <= 0 || up.Load() != 500_000 {
		t.Fatalf("%+v uploaded=%d", s, up.Load())
	}
	if len(phases) != 3 || phases[0] != PhaseLatency || phases[2] != PhaseUpload {
		t.Fatal(phases)
	}
	for name, m := range map[string]measure.M[measure.Latency]{"idle": s.IdleLatency, "down": s.DownloadLatency} {
		if !m.OK() || m.Source != "tcp" || m.Method == "" || m.At.IsZero() {
			t.Fatalf("%s: %+v", name, m)
		}
	}
	// Same probe for idle and loaded latency, so the difference means something.
	if !measure.SameOrigin(s.IdleLatency, s.DownloadLatency) {
		t.Fatal("idle and loaded latency must share source and method")
	}
}

func TestLatencyDiscardsFirstRequest(t *testing.T) {
	var up atomic.Int64
	c := testClient(t, handler(&up))
	m := c.Latency(context.Background())
	if !m.OK() || len(m.Value.Samples) != 5 {
		t.Fatalf("%+v", m)
	}
}

func TestRunUnreachable(t *testing.T) {
	c := New("http://127.0.0.1:1")
	c.ProbeHost, c.ProbePort = "127.0.0.1", 1 // refused counts as an answer...
	c.IdleSamples, c.LoadInterval = 1, time.Millisecond
	_, err := c.Run(context.Background(), nil)
	if err != nil {
		t.Fatal("idle probe answered (RST), so not everything failed")
	}
	c.ProbeHost = "10.255.255.1" // ...a black hole does not
	if _, ok := probeAnswers(c); ok {
		t.Skip("10.255.255.1 answers on this network")
	}
	_, err = c.Run(context.Background(), nil)
	if !errors.Is(err, ErrUnreachable) {
		t.Fatal(err)
	}
}

func probeAnswers(c *Client) (float64, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	return c.sampler(ctx)
}

func TestHTTPErrorIsFailure(t *testing.T) {
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusServiceUnavailable)
	}))
	if _, err := c.Download(context.Background()); err == nil {
		t.Fatal("503 must fail")
	}
	if _, err := c.Upload(context.Background()); err == nil {
		t.Fatal("503 must fail")
	}
	s, err := c.Run(context.Background(), nil)
	if err != nil || s.Download != 0 || s.DownloadLatency.Kind != measure.Failed {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestDownloadCapped(t *testing.T) {
	var up atomic.Int64
	c := testClient(t, handler(&up))
	c.DownloadBytes = 1 << 30
	c.DownloadMax = 150 * time.Millisecond
	start := time.Now()
	if v, err := c.Download(context.Background()); err != nil || v <= 0 {
		t.Fatal(v, err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("download not capped")
	}
}

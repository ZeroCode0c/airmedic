// Package speedtest measures throughput against speed.cloudflare.com and, while
// each transfer runs, how much latency grows (bufferbloat).
package speedtest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/measure"
	"github.com/ZeroCode0c/airmedic/internal/probe"
	"github.com/ZeroCode0c/airmedic/internal/report"
)

// Phase names the step that is running, for progress output.
type Phase string

const (
	PhaseLatency  Phase = "latency"
	PhaseDownload Phase = "download"
	PhaseUpload   Phase = "upload"
)

// ErrUnreachable is returned only when every phase failed.
var ErrUnreachable = errors.New("speed.err.unreachable")

// Client holds the endpoints; the zero value is not usable, use Default or New.
type Client struct {
	BaseURL       string // e.g. https://speed.cloudflare.com
	ProbeHost     string // TCP target sampled for latency under load
	ProbePort     int
	HTTP          *http.Client
	DownloadBytes int
	DownloadMax   time.Duration // stop counting after this long
	UploadBytes   int
	LoadInterval  time.Duration // between latency samples under load
	IdleSamples   int
}

// New returns a client for baseURL with the production defaults.
func New(baseURL string) *Client {
	return &Client{
		BaseURL:       baseURL,
		ProbeHost:     "1.1.1.1",
		ProbePort:     443,
		HTTP:          &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 2}},
		DownloadBytes: 25_000_000,
		DownloadMax:   10 * time.Second,
		UploadBytes:   10_000_000,
		LoadInterval:  200 * time.Millisecond,
		IdleSamples:   8,
	}
}

// Default talks to speed.cloudflare.com.
var Default = New("https://speed.cloudflare.com")

// Mbps from bytes over a duration in ms, rounded to 0.01.
func Mbps(bytes int64, ms float64) float64 {
	if ms <= 0 {
		return 0
	}
	return math.Round(float64(bytes)*8/(ms/1000)/1_000_000*100) / 100
}

// Median, -1 for no values.
func Median(v []float64) float64 {
	if len(v) == 0 {
		return -1
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func (c *Client) get(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cache-Control", "no-store")
	req.Header.Set("User-Agent", "airmedic")
	return c.HTTP.Do(req)
}

// Latency is the HTTP round trip of tiny requests on a warm connection (the
// first one pays for DNS and TLS and is discarded).
func (c *Client) Latency(ctx context.Context) measure.M[measure.Latency] {
	start := time.Now()
	const n = 6
	var samples []float64
	lost := 0
	for i := 0; i < n; i++ {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		t0 := time.Now()
		res, err := c.get(rctx, "/__down?bytes=0")
		ok := err == nil
		if ok {
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			ok = res.StatusCode == http.StatusOK
		}
		cancel()
		if i == 0 {
			continue
		}
		if ok {
			samples = append(samples, float64(time.Since(t0).Microseconds())/1000)
		} else {
			lost++
		}
	}
	if len(samples) == 0 {
		return measure.NoneAs[measure.Latency](measure.Timeout, "speed test server did not answer").
			Via("http round trip").Timed(start, time.Since(start))
	}
	return measure.Of(measure.Stats(samples, lost), "http").Via("http round trip").Timed(start, time.Since(start))
}

// Download reads for at most DownloadMax, timing from the first byte.
func (c *Client) Download(ctx context.Context) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, c.DownloadMax+5*time.Second)
	defer cancel()
	res, err := c.get(ctx, "/__down?bytes="+strconv.Itoa(c.DownloadBytes))
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, errors.New("HTTP " + res.Status)
	}
	buf := make([]byte, 64<<10)
	var received int64
	var first time.Time
	for {
		n, err := res.Body.Read(buf)
		if n > 0 {
			if first.IsZero() {
				first = time.Now()
			}
			received += int64(n)
			if time.Since(first) > c.DownloadMax {
				break
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			if received == 0 {
				return 0, err
			}
			break
		}
	}
	if received == 0 {
		return 0, errors.New("empty response")
	}
	return Mbps(received, float64(time.Since(first).Microseconds())/1000), nil
}

// Upload posts UploadBytes and times the whole request.
func (c *Client) Upload(ctx context.Context) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body := bytes.NewReader(make([]byte, c.UploadBytes))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/__up", body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("User-Agent", "airmedic")
	start := time.Now()
	res, err := c.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, errors.New("HTTP " + res.Status)
	}
	return Mbps(int64(c.UploadBytes), float64(time.Since(start).Microseconds())/1000), nil
}

func (c *Client) sampler(ctx context.Context) (float64, bool) {
	return probe.ConnectTime(ctx, c.ProbeHost, c.ProbePort, probe.ReplyTimeout)
}

func (c *Client) method() string {
	return "tcp connect " + net.JoinHostPort(c.ProbeHost, strconv.Itoa(c.ProbePort))
}

func (c *Client) loaded(l measure.Latency, start time.Time, what string) measure.M[measure.Latency] {
	if len(l.Samples) == 0 {
		return measure.NoneAs[measure.Latency](measure.Timeout, "no latency sample answered during the "+what).
			Via(c.method()).Timed(start, time.Since(start))
	}
	return measure.Of(l, "tcp").Via(c.method()).Timed(start, time.Since(start))
}

// Run measures idle latency, then download and upload with latency sampled
// under each load, all with the same TCP probe so that the difference is the
// queueing the load caused and not a change of method. A failed phase is 0 /
// not OK; the error is ErrUnreachable only when everything failed.
func (c *Client) Run(ctx context.Context, onPhase func(Phase)) (report.Speed, error) {
	if onPhase == nil {
		onPhase = func(Phase) {}
	}
	var s report.Speed
	onPhase(PhaseLatency)
	idleStart := time.Now()
	idle := probe.TCP(ctx, c.ProbeHost, c.ProbePort, c.IdleSamples, c.LoadInterval)
	s.IdleLatency = idle.Via(c.method()).Timed(idleStart, time.Since(idleStart))

	onPhase(PhaseDownload)
	t := time.Now()
	dl, dlLat, err := probe.UnderLoad(ctx, c.sampler, c.Download, c.LoadInterval)
	if err != nil {
		dl = 0
		s.DownloadLatency = measure.NoneAs[measure.Latency](measure.Failed, "download failed: "+err.Error()).Via(c.method())
	} else {
		s.DownloadLatency = c.loaded(dlLat, t, "download")
	}
	s.Download = dl

	onPhase(PhaseUpload)
	t = time.Now()
	ul, ulLat, err := probe.UnderLoad(ctx, c.sampler, c.Upload, c.LoadInterval)
	if err != nil {
		ul = 0
		s.UploadLatency = measure.NoneAs[measure.Latency](measure.Failed, "upload failed: "+err.Error()).Via(c.method())
	} else {
		s.UploadLatency = c.loaded(ulLat, t, "upload")
	}
	s.Upload = ul

	if !s.IdleLatency.OK() && s.Download == 0 && s.Upload == 0 {
		return s, ErrUnreachable
	}
	return s, nil
}

// Latency, Download, Upload and Run use Default.
func Latency(ctx context.Context) measure.M[measure.Latency] { return Default.Latency(ctx) }
func Download(ctx context.Context) (float64, error)          { return Default.Download(ctx) }
func Upload(ctx context.Context) (float64, error)            { return Default.Upload(ctx) }
func Run(ctx context.Context, onPhase func(Phase)) (report.Speed, error) {
	return Default.Run(ctx, onPhase)
}

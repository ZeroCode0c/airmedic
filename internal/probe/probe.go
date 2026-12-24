// Package probe measures latency without depending on text tools where it can:
// ICMP through an unprivileged socket, TCP handshakes, DNS lookups. The ping
// binary is only a fallback, and every result says which source produced it.
package probe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"

	"github.com/ZeroCode0c/airmedic/internal/execx"
	"github.com/ZeroCode0c/airmedic/internal/measure"
)

// ReplyTimeout is how long one probe waits for an answer.
const ReplyTimeout = 2 * time.Second

func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// ── ICMP ───────────────────────────────────────────────────────────

// ICMP sends `count` echo requests `interval` apart. It uses an unprivileged
// ICMP datagram socket (Linux with net.ipv4.ping_group_range, macOS) and falls
// back to the ping binary (Windows, or when the socket is not allowed). Nothing
// answering is Unavailable, never -1, so a silent router cannot pass for a fast one.
func ICMP(ctx context.Context, host string, count int, interval time.Duration) measure.M[measure.Latency] {
	if count < 1 {
		count = 1
	}
	start := time.Now()
	ip, err := resolveIP(ctx, host)
	if err != nil {
		return measure.NoneAs[measure.Latency](measure.Failed, "cannot resolve "+host).Timed(start, time.Since(start))
	}
	var sockErr error = errors.New("no unprivileged ICMP sockets on " + runtime.GOOS)
	if runtime.GOOS != "windows" {
		samples, lost, err := icmpSocket(ctx, ip, count, interval)
		if err == nil {
			method := "udp4 echo"
			if ip.To4() == nil {
				method = "udp6 echo"
			}
			var m measure.M[measure.Latency]
			if len(samples) == 0 {
				m = measure.NoneAs[measure.Latency](measure.Timeout, "no ICMP answer from "+host)
			} else {
				m = measure.Of(measure.Stats(samples, lost), "icmp")
			}
			return m.Via(method).Timed(start, time.Since(start))
		}
		sockErr = err
	}
	return pingBinary(ctx, ip.String(), count, sockErr).Timed(start, time.Since(start))
}

func resolveIP(ctx context.Context, host string) (net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		return ip, nil
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, errors.New("unresolved")
	}
	for _, ip := range ips {
		if ip.To4() != nil {
			return ip, nil
		}
	}
	return ips[0], nil
}

var icmpSeq struct {
	sync.Mutex
	n uint16
}

func nextSeq() int {
	icmpSeq.Lock()
	defer icmpSeq.Unlock()
	icmpSeq.n++
	return int(icmpSeq.n)
}

// icmpSocket returns an error only when the socket itself is not available, so
// the caller can fall back to the ping binary.
func icmpSocket(ctx context.Context, ip net.IP, count int, interval time.Duration) ([]float64, int, error) {
	v4 := ip.To4() != nil
	network, addr, proto := "udp6", "::", 58
	var echoType, replyType icmp.Type = ipv6.ICMPTypeEchoRequest, ipv6.ICMPTypeEchoReply
	if v4 {
		network, addr, proto = "udp4", "0.0.0.0", 1
		echoType, replyType = ipv4.ICMPTypeEcho, ipv4.ICMPTypeEchoReply
	}
	conn, err := icmp.ListenPacket(network, addr)
	if err != nil {
		return nil, 0, err
	}
	defer conn.Close()
	dst := &net.UDPAddr{IP: ip}
	id := os.Getpid() & 0xffff // the kernel replaces it for datagram sockets; we match on seq
	var samples []float64
	lost := 0
	buf := make([]byte, 1500)
	for i := 0; i < count; i++ {
		if i > 0 && !sleep(ctx, interval) {
			break
		}
		seq := nextSeq()
		msg := icmp.Message{Type: echoType, Body: &icmp.Echo{ID: id, Seq: seq, Data: []byte("airmedic")}}
		b, err := msg.Marshal(nil)
		if err != nil {
			return nil, 0, err
		}
		start := time.Now()
		if _, err := conn.WriteTo(b, dst); err != nil {
			if i == 0 && errors.Is(err, os.ErrPermission) {
				return nil, 0, err
			}
			lost++
			continue
		}
		deadline := start.Add(ReplyTimeout)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		_ = conn.SetReadDeadline(deadline)
		got := false
		for {
			n, peer, err := conn.ReadFrom(buf)
			if err != nil {
				break // timeout
			}
			rm, err := icmp.ParseMessage(proto, buf[:n])
			if err != nil || rm.Type != replyType {
				continue
			}
			echo, ok := rm.Body.(*icmp.Echo)
			if !ok || echo.Seq != seq {
				continue
			}
			if u, ok := peer.(*net.UDPAddr); ok && !u.IP.Equal(ip) {
				continue
			}
			samples = append(samples, ms(time.Since(start)))
			got = true
			break
		}
		if !got {
			lost++
		}
	}
	return samples, lost, nil
}

// pingBinary is the fallback when the ICMP socket is not available (sockErr says why).
func pingBinary(ctx context.Context, host string, count int, sockErr error) measure.M[measure.Latency] {
	const method = "ping binary"
	if !execx.Has("ping") {
		kind := measure.Failed
		if isPermission(sockErr) {
			kind = measure.Denied
		}
		return measure.NoneAs[measure.Latency](kind, "ICMP socket unavailable ("+sockErr.Error()+") and no ping binary").Via(method)
	}
	timeout := time.Duration(count+3) * ReplyTimeout
	out, err := execx.RunErr(ctx, timeout, "ping", pingArgs(runtime.GOOS, host, count, int(ReplyTimeout/time.Second))...)
	times := PingTimes(out)
	if len(times) > 0 {
		return measure.Of(measure.Stats(times, max(0, count-len(times))), "ping").Via(method)
	}
	if out == "" && err != nil {
		// ping printed nothing: it could not run (e.g. missing setuid/capability).
		kind := measure.Failed
		if strings.Contains(strings.ToLower(err.Error()), "permi") {
			kind = measure.Denied
		}
		return measure.NoneAs[measure.Latency](kind, "ping failed: "+err.Error()).Via(method)
	}
	return measure.NoneAs[measure.Latency](measure.Timeout, "no ICMP answer from "+host).Via(method)
}

func isPermission(err error) bool {
	return err != nil && (errors.Is(err, os.ErrPermission) || strings.Contains(strings.ToLower(err.Error()), "permi"))
}

// ── TCP ────────────────────────────────────────────────────────────

// ConnectTime is the round trip of one TCP handshake. A refused connection (RST)
// also proves the round trip, so it counts as an answer: a router that refuses
// port 80 is still alive. Timeouts and other errors give ok=false.
func ConnectTime(ctx context.Context, host string, port int, timeout time.Duration) (float64, bool) {
	d := net.Dialer{Timeout: timeout}
	start := time.Now()
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	elapsed := ms(time.Since(start))
	if err == nil {
		c.Close()
		return elapsed, true
	}
	if isRefused(err) {
		return elapsed, true
	}
	return 0, false
}

// TCP takes `count` sequential handshakes `interval` apart.
func TCP(ctx context.Context, host string, port, count int, interval time.Duration) measure.M[measure.Latency] {
	start := time.Now()
	l := tcpStats(ctx, host, port, count, interval, ReplyTimeout)
	method := "tcp connect :" + strconv.Itoa(port)
	if len(l.Samples) == 0 {
		return measure.NoneAs[measure.Latency](measure.Timeout, fmt.Sprintf("no TCP answer from %s port %d", host, port)).
			Via(method).Timed(start, time.Since(start))
	}
	return measure.Of(l, "tcp").Via(method).Timed(start, time.Since(start))
}

func tcpStats(ctx context.Context, host string, port, count int, interval, timeout time.Duration) measure.Latency {
	var samples []float64
	lost := 0
	for i := 0; i < count; i++ {
		if i > 0 && !sleep(ctx, interval) {
			break
		}
		if t, ok := ConnectTime(ctx, host, port, timeout); ok {
			samples = append(samples, t)
		} else {
			lost++
		}
	}
	return measure.Stats(samples, lost)
}

// GatewayPorts are tried in order; home routers almost always serve DNS or a web UI.
var GatewayPorts = []int{53, 80, 443}

// GatewayTCP measures the router on the first port that answers (port 0 = none).
func GatewayTCP(ctx context.Context, gw string, count int) (int, measure.M[measure.Latency]) {
	start := time.Now()
	if gw == "" {
		return 0, measure.NoneAs[measure.Latency](measure.Skipped, "no gateway")
	}
	for _, port := range GatewayPorts {
		if _, ok := ConnectTime(ctx, gw, port, 1500*time.Millisecond); !ok {
			continue
		}
		return port, TCP(ctx, gw, port, count, 150*time.Millisecond)
	}
	return 0, measure.NoneAs[measure.Latency](measure.Timeout, "gateway answers no TCP port (53, 80, 443)").
		Via("tcp connect").Timed(start, time.Since(start))
}

// ── DNS ────────────────────────────────────────────────────────────

// DNS times `count` lookups of random names (so no cache can answer) against one
// resolver ("system" = the configured one). NXDOMAIN is the resolver doing its
// job and counts as answered; timeouts and refusals count as failures.
func DNS(ctx context.Context, server string, count int) (measure.Latency, int) {
	var r *net.Resolver
	if server == "system" {
		r = &net.Resolver{}
	} else {
		r = ResolverFor(net.JoinHostPort(server, "53"))
	}
	return dnsBench(ctx, r, count, ReplyTimeout)
}

// ResolverFor sends every query to addr (host:port) with the pure-Go resolver.
func ResolverFor(addr string) *net.Resolver {
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	}
}

// IsAnswered reports whether a lookup error still means the resolver answered.
func IsAnswered(err error) bool {
	if err == nil {
		return true
	}
	var de *net.DNSError
	return errors.As(err, &de) && de.IsNotFound
}

func randomName() string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	// Rooted name: no search domains get appended, one query per lookup.
	return hex.EncodeToString(b) + ".example.com."
}

func dnsBench(ctx context.Context, r *net.Resolver, count int, timeout time.Duration) (measure.Latency, int) {
	var samples []float64
	failures := 0
	for i := 0; i < count; i++ {
		qctx, cancel := context.WithTimeout(ctx, timeout)
		start := time.Now()
		_, err := r.LookupNetIP(qctx, "ip4", randomName())
		elapsed := ms(time.Since(start))
		cancel()
		if IsAnswered(err) {
			samples = append(samples, elapsed)
		} else {
			failures++
		}
	}
	return measure.Stats(samples, failures), failures
}

// ── Under load ─────────────────────────────────────────────────────

// UnderLoad samples latency while load runs (bufferbloat: how much latency grows
// when the link is busy). Samples are sequential, one start every interval; a
// failed sample counts as lost, except one cut short by the end of the load.
// The load's error is returned after sampling has stopped.
func UnderLoad[T any](
	ctx context.Context,
	sample func(context.Context) (float64, bool),
	load func(context.Context) (T, error),
	interval time.Duration,
) (T, measure.Latency, error) {
	sctx, stop := context.WithCancel(ctx)
	var samples []float64
	lost := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		for sctx.Err() == nil {
			start := time.Now()
			v, ok := sample(sctx)
			if sctx.Err() != nil && !ok {
				break
			}
			if ok {
				samples = append(samples, v)
			} else {
				lost++
			}
			if !sleep(sctx, interval-time.Since(start)) {
				break
			}
		}
	}()
	res, err := load(ctx)
	stop()
	<-done
	return res, measure.Stats(samples, lost), err
}

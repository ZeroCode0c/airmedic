package probe

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"pgregory.net/rapid"

	"github.com/ZeroCode0c/airmedic/internal/measure"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func eq(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestPingParsing(t *testing.T) {
	lin := fixture(t, "ping-linux.txt")
	if got := PingTimes(lin); !eq(got, []float64{12.3, 10.1, 15.2}) {
		t.Fatal(got)
	}
	if v, ok := PingAverage(lin); !ok || v != 13 {
		t.Fatal(v, ok)
	}
	win := fixture(t, "ping-windows-es.txt")
	if got := PingTimes(win); !eq(got, []float64{3, 9}) {
		t.Fatal(got)
	}
	if v, ok := PingAverage(win); !ok || v != 5 {
		t.Fatal(v, ok)
	}
	cases := map[string][]float64{
		"64 bytes from 1.1.1.1: icmp_seq=1 ttl=57 time=12.3 ms": {12.3},
		"Reply from 192.168.1.1: bytes=32 time<1ms TTL=64":      {1},
		"Antwort von 1.1.1.1: Bytes=32 Zeit=4ms TTL=57":         {4},
		"Réponse de 1.1.1.1 : octets=32 temps=7 ms TTL=57":      {7},
		"Resposta de 1.1.1.1: bytes=32 tempo=2,5ms TTL=57":      {2.5},
	}
	for in, want := range cases {
		if got := PingTimes(in); !eq(got, want) {
			t.Errorf("%q: %v", in, got)
		}
	}
	if v, ok := PingAverage("round-trip min/avg/max/stddev = 9.802/11.402/13.001/1.306 ms"); !ok || v != 11 {
		t.Fatal(v)
	}
	if v, ok := PingAverage("    Minimum = 10ms, Maximum = 14ms, Average = 12ms"); !ok || v != 12 {
		t.Fatal(v)
	}
	for _, in := range []string{"", "3 packets transmitted, 0 received, 100% packet loss"} {
		if _, ok := PingAverage(in); ok {
			t.Errorf("%q must have no average", in)
		}
	}
}

func TestPingArgs(t *testing.T) {
	if a := strings.Join(pingArgs("darwin", "h", 3, 2), " "); a != "-c 3 -W 2000 h" {
		t.Fatal("macOS -W is in ms:", a)
	}
	if a := strings.Join(pingArgs("linux", "h", 3, 2), " "); a != "-c 3 -W 2 h" {
		t.Fatal(a)
	}
	if a := strings.Join(pingArgs("windows", "h", 3, 2), " "); a != "-n 3 -w 2000 h" {
		t.Fatal(a)
	}
}

func TestStatsProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := rapid.SliceOfN(rapid.Float64Range(0, 5000), 1, 50).Draw(t, "s")
		l := measure.Stats(s, 0)
		if l.Median < l.Min-0.05 || l.P90 < l.Median-0.05 || l.Jitter < 0 {
			t.Fatalf("%+v", l)
		}
	})
	if l := measure.Stats(nil, 3); l.Median != -1 || l.LossRatio() != 1 {
		t.Fatal(l)
	}
}

func TestTCPAnswersAndRefused(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	ctx := context.Background()
	m := TCP(ctx, "127.0.0.1", port, 3, time.Millisecond)
	if !m.OK() || len(m.Value.Samples) != 3 || m.Source != "tcp" || !strings.HasPrefix(m.Method, "tcp connect :") || m.At.IsZero() {
		t.Fatalf("%+v", m)
	}
	// A closed port answers with RST: still a round trip.
	closed, _ := net.Listen("tcp", "127.0.0.1:0")
	cport := closed.Addr().(*net.TCPAddr).Port
	closed.Close()
	if _, ok := ConnectTime(ctx, "127.0.0.1", cport, time.Second); !ok {
		t.Fatal("ECONNREFUSED must count as an answer")
	}
}

func TestTCPTimeout(t *testing.T) {
	_, ok := ConnectTime(context.Background(), "10.255.255.1", 9, 150*time.Millisecond)
	if ok {
		t.Skip("10.255.255.1 is reachable or rejected quickly on this network")
	}
	m := TCP(context.Background(), "10.255.255.1", 9, 1, 0)
	if m.Kind != measure.Timeout && m.OK() {
		t.Fatalf("%+v", m)
	}
}

func TestGatewayTCPNoGateway(t *testing.T) {
	if p, m := GatewayTCP(context.Background(), "", 3); p != 0 || m.OK() || m.Kind != measure.Skipped {
		t.Fatal(p, m)
	}
}

// fakeDNS answers every query with NXDOMAIN, or drops it when silent is set.
func fakeDNS(t *testing.T, silent bool) (string, *atomic.Int32) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	var n atomic.Int32
	go func() {
		buf := make([]byte, 1500)
		for {
			k, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			n.Add(1)
			if silent {
				continue
			}
			var p dnsmessage.Parser
			h, err := p.Start(buf[:k])
			if err != nil {
				continue
			}
			q, err := p.Question()
			if err != nil {
				continue
			}
			b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: h.ID, Response: true, RCode: dnsmessage.RCodeNameError, RecursionAvailable: true})
			_ = b.StartQuestions()
			_ = b.Question(q)
			out, _ := b.Finish()
			_, _ = pc.WriteTo(out, addr)
		}
	}()
	return pc.LocalAddr().String(), &n
}

func TestDNSNXDomainCountsAsAnswered(t *testing.T) {
	addr, n := fakeDNS(t, false)
	l, failures := dnsBench(context.Background(), ResolverFor(addr), 4, time.Second)
	if failures != 0 || len(l.Samples) != 4 {
		t.Fatalf("failures=%d %+v", failures, l)
	}
	if n.Load() != 4 {
		t.Fatalf("one query per lookup expected (rooted name, A only), got %d", n.Load())
	}
}

func TestDNSSilentServerFails(t *testing.T) {
	addr, _ := fakeDNS(t, true)
	l, failures := dnsBench(context.Background(), ResolverFor(addr), 2, 150*time.Millisecond)
	if failures != 2 || len(l.Samples) != 0 || l.Lost != 2 {
		t.Fatalf("failures=%d %+v", failures, l)
	}
}

func TestIsAnswered(t *testing.T) {
	if !IsAnswered(&net.DNSError{IsNotFound: true}) || IsAnswered(&net.DNSError{IsTimeout: true}) || IsAnswered(errors.New("x")) {
		t.Fatal()
	}
}

func TestUnderLoadStopsWithLoad(t *testing.T) {
	var calls atomic.Int32
	sample := func(ctx context.Context) (float64, bool) {
		calls.Add(1)
		return 5, true
	}
	load := func(ctx context.Context) (int, error) {
		time.Sleep(55 * time.Millisecond)
		return 42, nil
	}
	res, l, err := UnderLoad(context.Background(), sample, load, 10*time.Millisecond)
	if err != nil || res != 42 || len(l.Samples) < 3 {
		t.Fatal(res, l, err)
	}
	after := calls.Load()
	time.Sleep(40 * time.Millisecond)
	if calls.Load() != after {
		t.Fatal("sampling continued after the load finished")
	}
}

func TestUnderLoadErrorAndCutShortSample(t *testing.T) {
	boom := errors.New("boom")
	sample := func(ctx context.Context) (float64, bool) {
		<-ctx.Done() // blocks until the load ends, then fails: not a loss
		return 0, false
	}
	_, l, err := UnderLoad(context.Background(), sample, func(context.Context) (int, error) {
		time.Sleep(20 * time.Millisecond)
		return 0, boom
	}, 5*time.Millisecond)
	if !errors.Is(err, boom) || l.Lost != 0 {
		t.Fatal(l, err)
	}
	var i atomic.Int32
	_, l, _ = UnderLoad(context.Background(), func(context.Context) (float64, bool) {
		return 1, i.Add(1)%2 == 0
	}, func(context.Context) (int, error) { time.Sleep(60 * time.Millisecond); return 0, nil }, 5*time.Millisecond)
	if l.Lost == 0 || len(l.Samples) == 0 {
		t.Fatal("failed samples during the load are losses", l)
	}
}

func TestICMPLoopback(t *testing.T) {
	m := ICMP(context.Background(), "127.0.0.1", 2, 10*time.Millisecond)
	if !m.OK() {
		// Sandboxes without ICMP sockets and without ping: must say why, not -1.
		if m.Reason == "" || m.Method == "" {
			t.Fatalf("%+v", m)
		}
		t.Skip("no ICMP on this machine: ", m.Kind, m.Reason)
	}
	if m.Source != "icmp" && m.Source != "ping" {
		t.Fatal(m.Source)
	}
	if m.Method == "" || m.Took <= 0 {
		t.Fatalf("%+v", m)
	}
}

func TestICMPUnresolvable(t *testing.T) {
	m := ICMP(context.Background(), "nonexistent.invalid", 1, 0)
	if m.OK() || m.Kind != measure.Failed {
		t.Fatalf("%+v", m)
	}
}

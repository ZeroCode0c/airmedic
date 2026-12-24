package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/alerts"
	"github.com/ZeroCode0c/airmedic/internal/monitor"
	"github.com/ZeroCode0c/airmedic/internal/store"
)

var token = strings.Repeat("a", 48)

type env struct {
	t     *testing.T
	base  string
	host  string
	mon   *monitor.Monitor
	cfg   *alerts.Config
	mu    sync.Mutex
	calls [][]string
	log   []alerts.Event
	srv   *http.Server
}

func (e *env) record(c ...string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls = append(e.calls, c)
}

func (e *env) getCalls() [][]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([][]string{}, e.calls...)
}

func start(t *testing.T, mutate func(*Options)) *env {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	var counter uint64
	var cmu sync.Mutex
	mon, err := monitor.New(5*time.Second, "x", monitor.Deps{
		GetBytes: func(context.Context) (monitor.Bytes, error) {
			cmu.Lock()
			defer cmu.Unlock()
			counter += 1_000_000
			return monitor.Bytes{Rx: counter, Tx: counter / 2}, nil
		},
		Ping: func(context.Context, string) float64 { return 10 },
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	var h store.History
	for i := 0; i < 1000; i++ {
		ts := now - int64(1000-i)*1000
		h.Bandwidth = append(h.Bandwidth, store.BandwidthPoint{Timestamp: ts, DownloadMbps: 1, UploadMbps: 1})
		h.Latency = append(h.Latency, store.LatencyPoint{Timestamp: ts, Ms: 10})
	}
	// One point 2 days old, for the range filter.
	h.Bandwidth = append([]store.BandwidthPoint{{Timestamp: now - 48*3600*1000}}, h.Bandwidth...)
	h.Latency = append([]store.LatencyPoint{{Timestamp: now - 48*3600*1000}}, h.Latency...)
	mon.Load(h)

	e := &env{t: t, mon: mon, cfg: alerts.Default(), host: "127.0.0.1:" + strconv.Itoa(port)}
	e.base = "http://" + e.host
	opt := Options{
		Monitor: mon, Alerts: e.cfg, Token: token, Host: "127.0.0.1", Port: port,
		Static: fstest.MapFS{
			"index.html":    {Data: []byte("<h1>app</h1>")},
			"assets/app.js": {Data: []byte("console.log(1)")},
		},
		Deps: Deps{
			SavedNetworks: func(context.Context) ([]Network, error) { return []Network{{Name: "HomeOffice"}}, nil },
			Password:      func(context.Context, string) (string, error) { return "s3cret", nil },
			Security:      func(context.Context, string) string { return "WPA2" },
			DNSServers:    func(context.Context) []string { return []string{"1.1.1.1"} },
			SetDNS:        func(_ context.Context, s []string) error { e.record(append([]string{"set"}, s...)...); return nil },
			ResetDNS:      func(context.Context) error { e.record("reset"); return nil },
			DescribeDNS:   func(string) string { return "Cloudflare" },
			Devices:       func(context.Context) ([]Device, error) { return nil, nil },
			LocalIP:       func(context.Context) string { return "192.0.2.20" },
			Gateway:       func(context.Context) string { return "192.0.2.1" },
			AlertLog: func() []alerts.Event {
				e.mu.Lock()
				defer e.mu.Unlock()
				return append([]alerts.Event{}, e.log...)
			},
			SaveAlerts: func(*alerts.Config) error { return nil },
		},
	}
	if mutate != nil {
		mutate(&opt)
	}
	e.srv = New(opt)
	go func() { _ = e.srv.Serve(ln) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := e.srv.Shutdown(ctx); err != nil {
			t.Errorf("shutdown hung: %v", err)
		}
	})
	return e
}

type resp struct {
	status int
	header http.Header
	body   string
}

type reqOpt struct {
	method  string
	headers map[string]string
	body    string
	noAuth  bool
}

// do sends the raw path (no cleaning), like curl --path-as-is.
func (e *env) do(path string, o reqOpt) resp {
	e.t.Helper()
	conn, err := net.Dial("tcp", e.host)
	if err != nil {
		e.t.Fatal(err)
	}
	defer conn.Close()
	method := o.method
	if method == "" {
		method = "GET"
	}
	h := map[string]string{"Host": e.host, "Connection": "close"}
	if !o.noAuth {
		h["Cookie"] = Cookie + "=" + token
	}
	for k, v := range o.headers {
		h[k] = v
	}
	if o.body != "" || method == "POST" {
		h["Content-Length"] = strconv.Itoa(len(o.body))
	}
	var b strings.Builder
	b.WriteString(method + " " + path + " HTTP/1.1\r\n")
	for k, v := range h {
		b.WriteString(k + ": " + v + "\r\n")
	}
	b.WriteString("\r\n" + o.body)
	if _, err := io.WriteString(conn, b.String()); err != nil {
		e.t.Fatal(err)
	}
	r, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		e.t.Fatal(err)
	}
	defer r.Body.Close()
	data, _ := io.ReadAll(r.Body)
	return resp{r.StatusCode, r.Header, string(data)}
}

func (e *env) post(path string, body any) resp {
	data, _ := json.Marshal(body)
	return e.do(path, reqOpt{method: "POST", headers: map[string]string{"Content-Type": "application/json"}, body: string(data)})
}

func TestAPINeedsToken(t *testing.T) {
	e := start(t, nil)
	r := e.do("/api/password/HomeOffice", reqOpt{noAuth: true})
	if r.status != 401 || strings.Contains(r.body, "s3cret") {
		t.Fatalf("regression: any site or LAN device could read passwords: %d %s", r.status, r.body)
	}
	for _, p := range []string{"/events", "/api/status", "/api/alerts", "/api/nope"} {
		if r := e.do(p, reqOpt{noAuth: true}); r.status != 401 {
			t.Errorf("%s: %d", p, r.status)
		}
	}
	if r := e.do("/api/status", reqOpt{noAuth: true, headers: map[string]string{"Cookie": Cookie + "=" + strings.Repeat("b", 48)}}); r.status != 401 {
		t.Error("wrong cookie accepted")
	}
	if r := e.do("/api/status", reqOpt{noAuth: true, headers: map[string]string{"Authorization": "Bearer " + token[:47]}}); r.status != 401 {
		t.Error("short bearer accepted")
	}
}

func TestCookieOrBearer(t *testing.T) {
	e := start(t, nil)
	var pw map[string]string
	_ = json.Unmarshal([]byte(e.do("/api/password/HomeOffice", reqOpt{}).body), &pw)
	if pw["password"] != "s3cret" {
		t.Fatalf("%v", pw)
	}
	if r := e.do("/api/status", reqOpt{noAuth: true, headers: map[string]string{"Authorization": "Bearer " + token}}); r.status != 200 {
		t.Fatalf("bearer: %d", r.status)
	}
}

func TestNoCORS(t *testing.T) {
	e := start(t, nil)
	r := e.do("/api/networks", reqOpt{headers: map[string]string{"Origin": "https://evil.example"}})
	if r.header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("CORS header sent")
	}
	var nets []Network
	_ = json.Unmarshal([]byte(r.body), &nets)
	if len(nets) != 1 || nets[0].Security != "WPA2" {
		t.Fatalf("networks: %s", r.body)
	}
}

func TestAuthCookie(t *testing.T) {
	e := start(t, nil)
	if r := e.do("/auth?token=wrong", reqOpt{noAuth: true}); r.status != 401 || r.header.Get("Set-Cookie") != "" {
		t.Fatalf("wrong token: %d", r.status)
	}
	if r := e.do("/auth", reqOpt{noAuth: true}); r.status != 401 {
		t.Fatal("empty token")
	}
	r := e.do("/auth?token="+token, reqOpt{noAuth: true})
	c := r.header.Get("Set-Cookie")
	if r.status != 302 || r.header.Get("Location") != "/" || !strings.Contains(c, "HttpOnly") || !strings.Contains(c, "SameSite=Strict") || !strings.HasPrefix(c, Cookie+"="+token) {
		t.Fatalf("%d %q", r.status, c)
	}
}

func TestForeignHost(t *testing.T) {
	e := start(t, nil)
	for _, h := range []string{"evil.example:80", "evil.example", "127.0.0.1:1", "localhost"} {
		if r := e.do("/api/networks", reqOpt{headers: map[string]string{"Host": h}}); r.status != 421 {
			t.Errorf("Host %q: %d (DNS rebinding)", h, r.status)
		}
	}
	port := strings.Split(e.host, ":")[1]
	for _, h := range []string{"localhost:" + port, "[::1]:" + port} {
		if r := e.do("/api/status", reqOpt{headers: map[string]string{"Host": h}}); r.status != 200 {
			t.Errorf("Host %q: %d", h, r.status)
		}
	}
}

func TestCrossOriginWrites(t *testing.T) {
	e := start(t, nil)
	for _, o := range []string{"https://evil.example", "null", "http://" + e.host + ".evil.example"} {
		r := e.do("/api/dns", reqOpt{method: "POST", headers: map[string]string{"Origin": o, "Content-Type": "application/json"}, body: `{"primary":"6.6.6.6"}`})
		if r.status != 403 {
			t.Errorf("Origin %q: %d", o, r.status)
		}
	}
	r := e.do("/api/dns", reqOpt{method: "POST", headers: map[string]string{"Sec-Fetch-Site": "cross-site", "Content-Type": "application/json"}, body: `{"primary":"6.6.6.6"}`})
	if r.status != 403 {
		t.Errorf("Sec-Fetch-Site cross-site: %d", r.status)
	}
	if c := e.getCalls(); len(c) != 0 {
		t.Fatalf("DNS was changed: %v", c)
	}
	r = e.do("/api/dns", reqOpt{method: "POST", headers: map[string]string{"Origin": "http://" + e.host, "Content-Type": "application/json"}, body: `{"primary":"9.9.9.9"}`})
	if r.status != 200 {
		t.Fatalf("same origin: %d %s", r.status, r.body)
	}
}

func TestPathTraversal(t *testing.T) {
	e := start(t, func(o *Options) {
		o.Static = fstest.MapFS{"dist/index.html": {Data: []byte("app")}, "secret.txt": {Data: []byte("TOP SECRET")}}
		sub := fstest.MapFS{}
		for k, v := range o.Static.(fstest.MapFS) {
			if rest, ok := strings.CutPrefix(k, "dist/"); ok {
				sub[rest] = v
			}
		}
		// The dashboard only ever sees its own subtree: like fs.Sub(webui.FS, "dist").
		o.Static = sub
	})
	for _, p := range []string{"/../secret.txt", "/%2e%2e/secret.txt", "/assets/../../secret.txt", "/..%2fsecret.txt", "/%00", "/a\\..\\secret.txt", "/%E0%A4%A"} {
		r := e.do(p, reqOpt{})
		if strings.Contains(r.body, "TOP SECRET") {
			t.Fatalf("regression: %s leaked a file outside web/dist", p)
		}
	}
	for in, want := range map[string]string{"/": "index.html", "/a/../b.js": "b.js", "/../../etc/passwd": "etc/passwd", "/a\x00": "", `/a\b`: ""} {
		if got := StaticName(in); got != want {
			t.Errorf("StaticName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStatic(t *testing.T) {
	e := start(t, nil)
	r := e.do("/assets/app.js", reqOpt{})
	if r.body != "console.log(1)" || !strings.HasPrefix(r.header.Get("Content-Type"), "text/javascript") || !strings.Contains(r.header.Get("Cache-Control"), "immutable") {
		t.Fatalf("asset: %q %v", r.body, r.header)
	}
	if r := e.do("/history", reqOpt{}); !strings.Contains(r.body, "app") || r.status != 200 {
		t.Fatal("SPA fallback")
	}
	if r := e.do("/assets/missing.js", reqOpt{}); r.status != 404 {
		t.Fatalf("missing asset: %d", r.status)
	}
	if r := e.do("/", reqOpt{method: "POST"}); r.status != 405 {
		t.Fatalf("POST /: %d", r.status)
	}
	// The dashboard itself loads without the token (it then calls /auth or shows the login hint).
	if r := e.do("/", reqOpt{noAuth: true}); r.status != 200 {
		t.Fatalf("index: %d", r.status)
	}
}

func TestNoStaticBuilt(t *testing.T) {
	e := start(t, func(o *Options) { o.Static = fstest.MapFS{} })
	if r := e.do("/", reqOpt{}); r.status != 503 {
		t.Fatalf("%d", r.status)
	}
}

func TestBadBodies(t *testing.T) {
	e := start(t, nil)
	h := map[string]string{"Content-Type": "application/json"}
	if r := e.do("/api/dns", reqOpt{method: "POST", headers: h, body: "{nope"}); r.status != 400 {
		t.Fatalf("regression: malformed JSON must be 400, got %d", r.status)
	}
	for _, b := range []string{"[]", "null", "3", `"x"`} {
		if r := e.do("/api/alerts", reqOpt{method: "POST", headers: h, body: b}); r.status != 400 {
			t.Errorf("%s: %d", b, r.status)
		}
	}
	if r := e.do("/api/dns", reqOpt{method: "POST", headers: map[string]string{"Content-Type": "text/plain"}, body: "{}"}); r.status != 415 {
		t.Errorf("text/plain: %d", r.status)
	}
	big := `{"primary":"` + strings.Repeat("1", 70<<10) + `"}`
	if r := e.do("/api/dns", reqOpt{method: "POST", headers: h, body: big}); r.status != 413 {
		t.Errorf("big body: %d", r.status)
	}
	if r := e.do("/api/status", reqOpt{}); r.status != 200 {
		t.Fatal("server died")
	}
	var errBody map[string]any
	r := e.do("/api/nope", reqOpt{})
	_ = json.Unmarshal([]byte(r.body), &errBody)
	if r.status != 404 || errBody["ok"] != false {
		t.Fatalf("unknown API: %d %s", r.status, r.body)
	}
	if r := e.do("/api/status", reqOpt{method: "DELETE"}); r.status == 200 {
		t.Fatal("DELETE /api/status")
	}
}

func TestDNS(t *testing.T) {
	e := start(t, nil)
	for _, b := range []any{
		map[string]any{"primary": "1.1.1.1; rm -rf /"},
		map[string]any{"primary": 5},
		map[string]any{"primary": "1.1.1.1", "secondary": []any{"x"}},
		map[string]any{},
		map[string]any{"primary": "fe80::1%eth0"},
	} {
		if r := e.post("/api/dns", b); r.status != 400 || !strings.Contains(r.body, "dns.err.") {
			t.Errorf("%v: %d %s", b, r.status, r.body)
		}
	}
	if r := e.post("/api/dns", map[string]any{"primary": " 9.9.9.9 ", "secondary": "2620:fe::fe"}); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if r := e.post("/api/dns", map[string]any{"reset": true}); r.status != 200 {
		t.Fatal("reset")
	}
	c := e.getCalls()
	if len(c) != 2 || strings.Join(c[0], ",") != "set,9.9.9.9,2620:fe::fe" || c[1][0] != "reset" {
		t.Fatalf("%v", c)
	}
	var got struct {
		Servers []dnsEntry `json:"servers"`
	}
	_ = json.Unmarshal([]byte(e.do("/api/dns", reqOpt{}).body), &got)
	if len(got.Servers) != 1 || got.Servers[0].Provider != "Cloudflare" {
		t.Fatalf("%+v", got)
	}
}

func TestDNSFailure(t *testing.T) {
	e := start(t, func(o *Options) {
		o.Deps.SetDNS = func(context.Context, []string) error { return errors.New("dns.err.no_connection") }
		o.Deps.ResetDNS = func(context.Context) error { return errors.New("exit status 8") }
	})
	if r := e.post("/api/dns", map[string]any{"primary": "1.1.1.1"}); r.status != 400 {
		t.Fatalf("%d", r.status)
	}
	if r := e.post("/api/dns", map[string]any{"reset": true}); r.status != 500 {
		t.Fatalf("%d", r.status)
	}
}

func TestAlerts(t *testing.T) {
	saved := 0
	e := start(t, func(o *Options) { o.Deps.SaveAlerts = func(*alerts.Config) error { saved++; return nil } })
	for _, rule := range []map[string]any{
		{"metric": "packetLoss", "condition": "above", "threshold": 1},
		{"metric": "latency", "condition": "above", "threshold": "x"},
		{"metric": "latency", "condition": "above", "threshold": 50, "webhookUrl": "file:///etc/passwd"},
	} {
		if r := e.post("/api/alerts", map[string]any{"action": "add", "rule": rule}); r.status != 400 {
			t.Errorf("%v: %d", rule, r.status)
		}
	}
	if r := e.post("/api/alerts", map[string]any{"action": "add", "rule": map[string]any{"metric": "latency", "condition": "above", "threshold": 50}}); r.status != 200 {
		t.Fatal("valid rule rejected")
	}
	var v alerts.View
	_ = json.Unmarshal([]byte(e.do("/api/alerts", reqOpt{}).body), &v)
	var added *alerts.Rule
	for i := range v.Rules {
		if v.Rules[i].Threshold == 50 {
			added = &v.Rules[i]
		}
	}
	if added == nil || !added.Enabled || !strings.HasPrefix(added.ID, "rule-") {
		t.Fatalf("%+v", v)
	}
	if r := e.post("/api/alerts", map[string]any{"action": "toggle", "id": added.ID, "enabled": false}); r.status != 200 {
		t.Fatal("toggle")
	}
	if r := e.post("/api/alerts", map[string]any{"action": "toggle", "id": "nope", "enabled": true}); r.status != 404 {
		t.Fatal("toggle missing")
	}
	if r := e.post("/api/alerts", map[string]any{"action": "explode"}); r.status != 400 {
		t.Fatal("bad action")
	}
	e.post("/api/alerts", map[string]any{"action": "delete", "id": added.ID})
	e.post("/api/alerts", map[string]any{"action": "notifications", "enabled": false})
	v = e.cfg.View()
	if len(v.Rules) != 2 || v.DesktopNotifications {
		t.Fatalf("%+v", v)
	}
	if saved != 4 {
		t.Fatalf("saved %d times", saved)
	}
	if r := e.do("/api/alerts", reqOpt{}); strings.Contains(r.body, "lastTriggered") {
		t.Fatal("runtime state exposed")
	}
	if r := e.do("/api/alerts/log", reqOpt{}); strings.TrimSpace(r.body) != "[]" {
		t.Fatalf("log %q", r.body)
	}
}

func TestHistoryRanges(t *testing.T) {
	e := start(t, nil)
	count := func(q string) int {
		var h struct {
			Bandwidth []store.BandwidthPoint `json:"bandwidth"`
			Total     string                 `json:"totalTransfer"`
		}
		_ = json.Unmarshal([]byte(e.do("/api/history"+q, reqOpt{}).body), &h)
		if h.Total == "" {
			t.Fatal("no totalTransfer")
		}
		return len(h.Bandwidth)
	}
	if n := count("?range=1h"); n != 1000 {
		t.Errorf("1h: %d", n)
	}
	if n := count(""); n != 1000 {
		t.Errorf("default 24h: %d", n)
	}
	if n := count("?range=bogus"); n != 1000 {
		t.Errorf("bogus → 24h: %d", n)
	}
	if n := count("?range=7d"); n != 1001 {
		t.Errorf("7d: %d", n)
	}
}

func TestStatus(t *testing.T) {
	e := start(t, nil)
	var s map[string]any
	_ = json.Unmarshal([]byte(e.do("/api/status", reqOpt{}).body), &s)
	for _, k := range []string{"downloadMbps", "uploadMbps", "latencyMs", "totalRxBytes", "totalTxBytes", "uptime"} {
		if _, ok := s[k]; !ok {
			t.Errorf("missing %s", k)
		}
	}
	if s["latencyMs"] != 10.0 {
		t.Errorf("%v", s)
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := start(t, nil)
	for _, p := range []string{"/", "/api/status", "/auth?token=x"} {
		r := e.do(p, reqOpt{})
		if r.header.Get("X-Frame-Options") != "DENY" || r.header.Get("Referrer-Policy") != "no-referrer" ||
			r.header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(r.header.Get("Content-Security-Policy"), "default-src 'self'") ||
			!strings.Contains(r.header.Get("Content-Security-Policy"), "font-src 'self' data:") {
			t.Errorf("%s: %v", p, r.header)
		}
	}
}

// sseReader reads events from /events.
type sseReader struct {
	conn net.Conn
	r    *bufio.Reader
}

func (e *env) openSSE(t *testing.T) *sseReader {
	conn, err := net.Dial("tcp", e.host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_, _ = io.WriteString(conn, "GET /events HTTP/1.1\r\nHost: "+e.host+"\r\nCookie: "+Cookie+"="+token+"\r\n\r\n")
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("%d %v", res.StatusCode, res.Header)
	}
	return &sseReader{conn, bufio.NewReader(res.Body)}
}

// next returns the next event name and data ("" name for a comment).
func (s *sseReader) next(t *testing.T) (string, string) {
	t.Helper()
	_ = s.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var name, data string
	for {
		line, err := s.r.ReadString('\n')
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case line == "":
			if name != "" || data != "" {
				return name, data
			}
		case strings.HasPrefix(line, ":"):
			return "", strings.TrimSpace(line[1:])
		case strings.HasPrefix(line, "event: "):
			name = line[7:]
		case strings.HasPrefix(line, "data: "):
			data = line[6:]
		}
	}
}

func TestSSE(t *testing.T) {
	e := start(t, func(o *Options) { o.Heartbeat = 50 * time.Millisecond; o.InfoPeriod = time.Hour })
	s := e.openSSE(t)

	name, data := s.next(t)
	if name != "history" {
		t.Fatalf("first event %q", name)
	}
	var h struct {
		Bandwidth []store.BandwidthPoint `json:"bandwidth"`
		Latency   []store.LatencyPoint   `json:"latency"`
		TotalRx   string                 `json:"totalRx"`
	}
	_ = json.Unmarshal([]byte(data), &h)
	if len(h.Bandwidth) != 720 || len(h.Latency) != 720 || h.TotalRx == "" {
		t.Fatalf("regression: history must be one capped event, got %d points", len(h.Bandwidth))
	}
	if name, data = s.next(t); name != "alert" || data != `{"log":[]}` {
		t.Fatalf("%s %s", name, data)
	}
	name, data = s.next(t)
	var info infoEvent
	_ = json.Unmarshal([]byte(data), &info)
	if name != "info" || info.Gateway != "192.0.2.1" || len(info.DNS) != 1 || info.StartedAt == 0 {
		t.Fatalf("%s %s", name, data)
	}
	if name, data = s.next(t); name != "" || data != "keep-alive" {
		t.Fatalf("heartbeat: %q %q", name, data)
	}

	// A sample becomes a tick; an alert fired on it is pushed right away.
	e.mon.Start(context.Background())
	e.mon.Stop()
	e.mu.Lock()
	e.log = []alerts.Event{{Message: "latency is 150ms (above 100ms)", Timestamp: 99}}
	e.mu.Unlock()
	e.mon.Sample(context.Background())
	seen := map[string]string{}
	for len(seen) < 2 {
		n, d := s.next(t)
		if n != "" {
			seen[n] = d
		}
	}
	var tick struct {
		BW      store.BandwidthPoint `json:"bw"`
		Lat     store.LatencyPoint   `json:"lat"`
		TotalRx string               `json:"totalRx"`
		TotalTx string               `json:"totalTx"`
	}
	if err := json.Unmarshal([]byte(seen["tick"]), &tick); err != nil || tick.Lat.Ms != 10 || tick.TotalTx == "" || tick.BW.Timestamp == 0 {
		t.Fatalf("tick %q", seen["tick"])
	}
	if !strings.Contains(seen["alert"], "150ms") {
		t.Fatalf("alert %q", seen["alert"])
	}
}

func TestSSEInfoRefresh(t *testing.T) {
	e := start(t, func(o *Options) { o.Heartbeat = time.Hour; o.InfoPeriod = 50 * time.Millisecond })
	s := e.openSSE(t)
	for i := 0; i < 3; i++ {
		s.next(t)
	}
	if n, _ := s.next(t); n != "info" {
		t.Fatalf("got %q", n)
	}
}

func TestShutdownEndsStreams(t *testing.T) {
	e := start(t, nil)
	s := e.openSSE(t)
	s.next(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := e.srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown blocked on an open SSE stream: %v", err)
	}
}

func TestHelpers(t *testing.T) {
	for h, want := range map[string]bool{"127.0.0.1": true, "127.1.2.3": true, "::1": true, "[::1]": true, "localhost": true, "0.0.0.0": false, "192.168.1.2": false, "": false} {
		if IsLoopback(h) != want {
			t.Errorf("IsLoopback(%q)", h)
		}
	}
	if a, b := NewToken(), NewToken(); len(a) != 48 || a == b {
		t.Fatal("token")
	}
	if _, err := DefaultValidateDNS("", ""); err == nil || err.Error() != "dns.err.missing" {
		t.Fatal(err)
	}
}

func TestNonLoopbackHostSkipsHostCheck(t *testing.T) {
	// Bound to all interfaces on purpose (--host 0.0.0.0): LAN names must work;
	// the token still protects the API.
	e := start(t, func(o *Options) { o.Host = "0.0.0.0" })
	if r := e.do("/api/status", reqOpt{headers: map[string]string{"Host": "airmedic.lan:1234"}}); r.status != 200 {
		t.Fatalf("%d", r.status)
	}
	if r := e.do("/api/status", reqOpt{noAuth: true, headers: map[string]string{"Host": "airmedic.lan:1234"}}); r.status != 401 {
		t.Fatalf("%d", r.status)
	}
}

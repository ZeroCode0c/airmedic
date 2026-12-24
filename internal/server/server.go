// Package server is the local dashboard: the embedded Svelte app, a JSON API and
// a Server-Sent Events stream. It is private by default: bound to loopback, every
// API call needs the per-run token (cookie set by /auth, or a Bearer header),
// foreign Host headers are refused (DNS rebinding) and so are cross-site writes.
// It has no platform code: data sources come in through Deps.
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/alerts"
	"github.com/ZeroCode0c/airmedic/internal/monitor"
)

// Cookie is the session cookie's name.
const Cookie = "airmedic_token"

const (
	maxBody           = 64 << 10
	sseHistoryPoints  = 720
	defaultHeartbeat  = 25 * time.Second
	defaultInfoPeriod = 60 * time.Second
)

// CSP allows only our own origin; data: fonts because Vite inlines small ones.
const CSP = "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

var securityHeaders = map[string]string{
	"X-Content-Type-Options":  "nosniff",
	"X-Frame-Options":         "DENY",
	"Referrer-Policy":         "no-referrer",
	"Content-Security-Policy": CSP,
}

// Network is a saved Wi-Fi profile as the dashboard shows it.
type Network struct {
	Name     string `json:"name"`
	Security string `json:"security"`
}

// Device is a LAN neighbour.
type Device struct {
	IP       string `json:"ip"`
	MAC      string `json:"mac"`
	Hostname string `json:"hostname"`
	Type     string `json:"type"` // vendor guess
}

// Deps are the data sources (mirrors ServerDeps of the TS version). Nil
// functions answer empty data; ValidateDNS nil uses a built-in IP check.
type Deps struct {
	SavedNetworks func(ctx context.Context) ([]Network, error)
	Password      func(ctx context.Context, name string) (string, error)
	Security      func(ctx context.Context, name string) string
	DNSServers    func(ctx context.Context) []string
	ValidateDNS   func(primary, secondary string) ([]string, error) // errors are dns.err.* keys
	SetDNS        func(ctx context.Context, servers []string) error
	ResetDNS      func(ctx context.Context) error
	DescribeDNS   func(server string) string
	Devices       func(ctx context.Context) ([]Device, error)
	LocalIP       func(ctx context.Context) string
	Gateway       func(ctx context.Context) string
	AlertLog      func() []alerts.Event
	SaveAlerts    func(c *alerts.Config) error
}

// Options configure New.
type Options struct {
	Monitor *monitor.Monitor
	Alerts  *alerts.Config
	Token   string
	Host    string // bind address; loopback also enables the Host header check
	Port    int
	Static  fs.FS // the built dashboard (webui.Dist()); index.html at its root
	Deps    Deps

	Heartbeat  time.Duration // SSE keep-alive comment, default 25 s
	InfoPeriod time.Duration // SSE info refresh, default 60 s
}

// IsLoopback reports whether host only accepts local connections.
func IsLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && a.IsLoopback()
}

// NewToken returns a random 48-hex-digit token.
func NewToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// DefaultValidateDNS accepts one or two IP addresses (v4 or v6).
func DefaultValidateDNS(primary, secondary string) ([]string, error) {
	var out []string
	for _, s := range []string{primary, secondary} {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, err := netip.ParseAddr(s); err != nil || strings.Contains(s, "%") {
			return nil, errors.New("dns.err.invalid")
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, errors.New("dns.err.missing")
	}
	return out, nil
}

type srv struct {
	opt     Options
	allowed map[string]bool
	done    chan struct{}

	mu      sync.Mutex
	clients map[chan sseMsg]struct{}
	lastLog int64 // newest alert timestamp already pushed
}

type sseMsg struct {
	event string
	data  []byte
}

// New builds the server (call ListenAndServe or Serve on it). Shutdown ends the
// SSE streams so it does not hang on them.
func New(opt Options) *http.Server {
	if opt.Heartbeat <= 0 {
		opt.Heartbeat = defaultHeartbeat
	}
	if opt.InfoPeriod <= 0 {
		opt.InfoPeriod = defaultInfoPeriod
	}
	if opt.Alerts == nil {
		opt.Alerts = alerts.Default()
	}
	if opt.Deps.ValidateDNS == nil {
		opt.Deps.ValidateDNS = DefaultValidateDNS
	}
	s := &srv{opt: opt, done: make(chan struct{}), clients: map[chan sseMsg]struct{}{}, allowed: map[string]bool{}}
	p := strconv.Itoa(opt.Port)
	for _, h := range []string{"127.0.0.1", "localhost", "[::1]", opt.Host} {
		if strings.Contains(h, ":") && !strings.HasPrefix(h, "[") {
			h = "[" + h + "]"
		}
		s.allowed[h+":"+p] = true
	}
	if log := s.alertLog(); len(log) > 0 {
		s.lastLog = log[0].Timestamp
	}

	var unsubscribe func()
	if opt.Monitor != nil {
		unsubscribe = opt.Monitor.OnData(s.onTick)
	}
	hs := &http.Server{
		Addr:              net.JoinHostPort(opt.Host, p),
		Handler:           s.handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	var once sync.Once
	hs.RegisterOnShutdown(func() {
		once.Do(func() {
			close(s.done)
			if unsubscribe != nil {
				unsubscribe()
			}
		})
	})
	return hs
}

// ── helpers ────────────────────────────────────────────────────────

type httpError struct {
	status int
	msg    string
}

func (e *httpError) Error() string { return e.msg }

func setHeaders(w http.ResponseWriter, contentType string) {
	h := w.Header()
	for k, v := range securityHeaders {
		h.Set(k, v)
	}
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", "no-store")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		status, data = http.StatusInternalServerError, []byte(`{"ok":false,"error":"internal error"}`)
	}
	setHeaders(w, "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": msg})
}

func failErr(w http.ResponseWriter, err error) {
	var he *httpError
	if errors.As(err, &he) {
		fail(w, he.status, he.msg)
		return
	}
	fail(w, http.StatusInternalServerError, "internal error")
}

func html(w http.ResponseWriter, status int, body string) {
	setHeaders(w, "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func safeEqual(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *srv) authorized(r *http.Request) bool {
	if c, err := r.Cookie(Cookie); err == nil && c.Value != "" && safeEqual(c.Value, s.opt.Token) {
		return true
	}
	auth := r.Header.Get("Authorization")
	tok, ok := strings.CutPrefix(auth, "Bearer ")
	return ok && safeEqual(strings.TrimSpace(tok), s.opt.Token)
}

func readJSON(w http.ResponseWriter, r *http.Request) (map[string]any, error) {
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		return nil, &httpError{http.StatusUnsupportedMediaType, "expected application/json"}
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return nil, &httpError{http.StatusRequestEntityTooLarge, "body too large"}
		}
		return nil, &httpError{http.StatusBadRequest, "invalid JSON body"}
	}
	var v map[string]any
	if json.Unmarshal(data, &v) != nil || v == nil {
		return nil, &httpError{http.StatusBadRequest, "invalid JSON body"}
	}
	return v, nil
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	default:
		return "\x00invalid" // never an IP: rejected by any validator
	}
}

// ── routing ────────────────────────────────────────────────────────

func (s *srv) handler() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /events", s.events)
	api.HandleFunc("GET /api/networks", s.networks)
	api.HandleFunc("GET /api/password/{name...}", s.password)
	api.HandleFunc("GET /api/dns", s.dnsGet)
	api.HandleFunc("POST /api/dns", s.dnsPost)
	api.HandleFunc("GET /api/devices", s.devices)
	api.HandleFunc("GET /api/alerts", s.alertsGet)
	api.HandleFunc("POST /api/alerts", s.alertsPost)
	api.HandleFunc("GET /api/alerts/log", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.alertLog()) })
	api.HandleFunc("GET /api/history", s.history)
	api.HandleFunc("GET /api/status", s.status)
	api.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, http.StatusNotFound, "not found") })

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// DNS-rebinding guard: on loopback, only answer to our own host names.
		if IsLoopback(s.opt.Host) && !s.allowed[r.Host] {
			fail(w, http.StatusMisdirectedRequest, "unexpected Host header")
			return
		}
		// Cross-site requests never get through, even with the cookie.
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); o != "" {
				u, err := url.Parse(o)
				if err != nil || u.Host != r.Host {
					fail(w, http.StatusForbidden, "cross-origin request")
					return
				}
			}
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				fail(w, http.StatusForbidden, "cross-origin request")
				return
			}
		}
		p := r.URL.Path
		if p == "/auth" {
			s.auth(w, r)
			return
		}
		if p == "/events" || strings.HasPrefix(p, "/api/") {
			if !s.authorized(r) {
				fail(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			api.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			fail(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.static(w, r)
	})
}

func (s *srv) auth(w http.ResponseWriter, r *http.Request) {
	given := r.URL.Query().Get("token")
	if given == "" || !safeEqual(given, s.opt.Token) {
		html(w, http.StatusUnauthorized, "<h1>Invalid or expired link</h1><p>Open the link printed by <code>airmedic monitor</code>.</p>")
		return
	}
	setHeaders(w, "text/plain; charset=utf-8")
	http.SetCookie(w, &http.Cookie{Name: Cookie, Value: s.opt.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.Header().Set("Location", "/")
	w.WriteHeader(http.StatusFound)
}

// ── static files ───────────────────────────────────────────────────

var mimeTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".svg":         "image/svg+xml",
	".json":        "application/json",
	".png":         "image/png",
	".ico":         "image/x-icon",
	".woff2":       "font/woff2",
	".webmanifest": "application/manifest+json",
}

func contentType(name string) string {
	ext := path.Ext(name)
	if t, ok := mimeTypes[ext]; ok {
		return t
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	return "application/octet-stream"
}

// StaticName maps a URL path to a name inside the dashboard FS, or "" when it is
// not a valid name. fs.FS names cannot climb out of the root, and this refuses
// NUL and backslashes as well.
func StaticName(urlPath string) string {
	if strings.ContainsAny(urlPath, "\x00\\") {
		return ""
	}
	name := strings.TrimPrefix(path.Clean("/"+urlPath), "/")
	if name == "" {
		name = "index.html"
	}
	if !fs.ValidPath(name) {
		return ""
	}
	return name
}

func (s *srv) static(w http.ResponseWriter, r *http.Request) {
	if s.opt.Static == nil {
		html(w, http.StatusServiceUnavailable, "<h1>Dashboard not built</h1><p>Run <code>make web</code> first.</p>")
		return
	}
	name := StaticName(r.URL.Path)
	if name == "" {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	data, err := fs.ReadFile(s.opt.Static, name)
	if err != nil {
		// SPA fallback for routes, a real 404 for missing assets.
		if path.Ext(name) != "" && name != "index.html" {
			fail(w, http.StatusNotFound, "not found")
			return
		}
		name = "index.html"
		if data, err = fs.ReadFile(s.opt.Static, name); err != nil {
			html(w, http.StatusServiceUnavailable, "<h1>Dashboard not built</h1><p>Run <code>make web</code> first.</p>")
			return
		}
	}
	setHeaders(w, contentType(name))
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// ── API ────────────────────────────────────────────────────────────

func (s *srv) alertLog() []alerts.Event {
	if s.opt.Deps.AlertLog == nil {
		return []alerts.Event{}
	}
	if l := s.opt.Deps.AlertLog(); l != nil {
		return l
	}
	return []alerts.Event{}
}

type dnsEntry struct {
	Address  string `json:"address"`
	Provider string `json:"provider"`
}

func (s *srv) dnsList(ctx context.Context) []dnsEntry {
	out := []dnsEntry{}
	if s.opt.Deps.DNSServers == nil {
		return out
	}
	for _, a := range s.opt.Deps.DNSServers(ctx) {
		p := ""
		if s.opt.Deps.DescribeDNS != nil {
			p = s.opt.Deps.DescribeDNS(a)
		}
		out = append(out, dnsEntry{a, p})
	}
	return out
}

type infoEvent struct {
	LocalIP   string     `json:"localIP"`
	Gateway   string     `json:"gateway"`
	DNS       []dnsEntry `json:"dns"`
	StartedAt int64      `json:"startedAt"`
}

func (s *srv) info(ctx context.Context) infoEvent {
	var i infoEvent
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		if s.opt.Deps.LocalIP != nil {
			i.LocalIP = s.opt.Deps.LocalIP(ctx)
		}
	}()
	go func() {
		defer wg.Done()
		if s.opt.Deps.Gateway != nil {
			i.Gateway = s.opt.Deps.Gateway(ctx)
		}
	}()
	var dns []dnsEntry
	go func() { defer wg.Done(); dns = s.dnsList(ctx) }()
	wg.Wait()
	i.DNS = dns
	if s.opt.Monitor != nil {
		i.StartedAt = s.opt.Monitor.Recent(0).StartedAt
	}
	return i
}

func (s *srv) networks(w http.ResponseWriter, r *http.Request) {
	out := []Network{}
	if s.opt.Deps.SavedNetworks != nil {
		list, err := s.opt.Deps.SavedNetworks(r.Context())
		if err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, n := range list {
			if n.Security == "" && s.opt.Deps.Security != nil {
				n.Security = s.opt.Deps.Security(r.Context(), n.Name)
			}
			out = append(out, Network{Name: n.Name, Security: n.Security})
		}
	}
	writeJSON(w, 200, out)
}

func (s *srv) password(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" {
		fail(w, http.StatusBadRequest, "bad network name")
		return
	}
	pw := ""
	if s.opt.Deps.Password != nil {
		pw, _ = s.opt.Deps.Password(r.Context(), name)
	}
	writeJSON(w, 200, map[string]string{"password": pw})
}

func (s *srv) dnsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"servers": s.dnsList(r.Context())})
}

func (s *srv) dnsPost(w http.ResponseWriter, r *http.Request) {
	body, err := readJSON(w, r)
	if err != nil {
		failErr(w, err)
		return
	}
	var opErr error
	if body["reset"] == true {
		if s.opt.Deps.ResetDNS == nil {
			opErr = errors.New("dns.err.unsupported")
		} else {
			opErr = s.opt.Deps.ResetDNS(r.Context())
		}
	} else {
		servers, verr := s.opt.Deps.ValidateDNS(str(body["primary"]), str(body["secondary"]))
		switch {
		case verr != nil:
			opErr = verr
		case s.opt.Deps.SetDNS == nil:
			opErr = errors.New("dns.err.unsupported")
		default:
			opErr = s.opt.Deps.SetDNS(r.Context(), servers)
		}
	}
	if opErr != nil {
		status := http.StatusInternalServerError
		if strings.HasPrefix(opErr.Error(), "dns.err.") {
			status = http.StatusBadRequest
		}
		fail(w, status, opErr.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *srv) devices(w http.ResponseWriter, r *http.Request) {
	out := []Device{}
	if s.opt.Deps.Devices != nil {
		list, err := s.opt.Deps.Devices(r.Context())
		if err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		out = append(out, list...)
	}
	writeJSON(w, 200, out)
}

func (s *srv) alertsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.opt.Alerts.View())
}

func ruleID() string {
	b := make([]byte, 2)
	_, _ = rand.Read(b)
	return "rule-" + strconv.FormatInt(time.Now().UnixMilli(), 36) + "-" + hex.EncodeToString(b)
}

func (s *srv) alertsPost(w http.ResponseWriter, r *http.Request) {
	body, err := readJSON(w, r)
	if err != nil {
		failErr(w, err)
		return
	}
	cfg := s.opt.Alerts
	id, _ := body["id"].(string)
	switch body["action"] {
	case "add":
		rule, err := alerts.ValidateRule(body["rule"])
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		rule.ID, rule.Enabled = ruleID(), true
		cfg.Add(rule)
	case "toggle":
		if !cfg.Toggle(id, body["enabled"] == true) {
			fail(w, http.StatusNotFound, "alerts.err.not_found")
			return
		}
	case "delete":
		cfg.Delete(id)
	case "notifications":
		cfg.SetNotifications(body["enabled"] == true)
	default:
		fail(w, http.StatusBadRequest, "alerts.err.action")
		return
	}
	if s.opt.Deps.SaveAlerts != nil {
		if err := s.opt.Deps.SaveAlerts(cfg); err != nil {
			fail(w, http.StatusInternalServerError, "alerts.err.save")
			return
		}
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

var ranges = map[string]time.Duration{"1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour}

func (s *srv) history(w http.ResponseWriter, r *http.Request) {
	d, ok := ranges[r.URL.Query().Get("range")]
	if !ok {
		d = ranges["24h"]
	}
	if s.opt.Monitor == nil {
		writeJSON(w, 200, map[string]any{"bandwidth": []any{}, "latency": []any{}, "totalTransfer": monitor.FormatBytes(0)})
		return
	}
	st := s.opt.Monitor.Since(s.opt.Monitor.Now().Add(-d).UnixMilli())
	writeJSON(w, 200, map[string]any{
		"bandwidth":     st.Bandwidth,
		"latency":       st.Latency,
		"totalTransfer": monitor.FormatBytes(st.TotalRx + st.TotalTx),
	})
}

func (s *srv) status(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"downloadMbps": 0.0, "uploadMbps": 0.0, "latencyMs": -1.0, "totalRxBytes": 0, "totalTxBytes": 0, "uptime": 0}
	if m := s.opt.Monitor; m != nil {
		st := m.Recent(1)
		if len(st.Bandwidth) > 0 {
			out["downloadMbps"], out["uploadMbps"] = st.Bandwidth[0].DownloadMbps, st.Bandwidth[0].UploadMbps
		}
		if len(st.Latency) > 0 {
			out["latencyMs"] = st.Latency[0].Ms
		}
		out["totalRxBytes"], out["totalTxBytes"] = st.TotalRx, st.TotalTx
		out["uptime"] = m.Now().UnixMilli() - st.StartedAt
	}
	writeJSON(w, 200, out)
}

// ── Server-Sent Events ─────────────────────────────────────────────

func encode(event string, v any) sseMsg {
	data, _ := json.Marshal(v)
	return sseMsg{event, data}
}

func (s *srv) broadcast(m sseMsg) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		select {
		case c <- m:
		default: // a slow client drops ticks rather than blocking the monitor
		}
	}
}

func (s *srv) onTick(p monitor.Point, t monitor.Totals) {
	s.broadcast(encode("tick", map[string]any{
		"bw": p.BW, "lat": p.Lat,
		"totalRx": monitor.FormatBytes(t.Rx), "totalTx": monitor.FormatBytes(t.Tx),
	}))
	// Alerts fired on this sample (the CLI checks them in an earlier listener)
	// reach open dashboards right away instead of on the next reconnect.
	log := s.alertLog()
	if len(log) == 0 {
		return
	}
	s.mu.Lock()
	changed := log[0].Timestamp != s.lastLog
	s.lastLog = log[0].Timestamp
	s.mu.Unlock()
	if changed {
		s.broadcast(encode("alert", map[string]any{"log": log}))
	}
}

func writeEvent(w io.Writer, m sseMsg) error {
	_, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", m.event, m.data)
	return err
}

func (s *srv) events(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	setHeaders(w, "text/event-stream; charset=utf-8")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	ch := make(chan sseMsg, 64)
	s.mu.Lock()
	s.clients[ch] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients, ch)
		s.mu.Unlock()
	}()

	// One capped history event: the client replaces its arrays with it.
	h := map[string]any{"bandwidth": []any{}, "latency": []any{}, "totalRx": monitor.FormatBytes(0), "totalTx": monitor.FormatBytes(0)}
	if s.opt.Monitor != nil {
		st := s.opt.Monitor.Recent(sseHistoryPoints)
		h = map[string]any{
			"bandwidth": st.Bandwidth, "latency": st.Latency,
			"totalRx": monitor.FormatBytes(st.TotalRx), "totalTx": monitor.FormatBytes(st.TotalTx),
		}
	}
	if writeEvent(w, encode("history", h)) != nil {
		return
	}
	_ = writeEvent(w, encode("alert", map[string]any{"log": s.alertLog()}))
	_ = writeEvent(w, encode("info", s.info(r.Context())))
	if rc.Flush() != nil {
		return
	}

	heartbeat := time.NewTicker(s.opt.Heartbeat)
	defer heartbeat.Stop()
	infoT := time.NewTicker(s.opt.InfoPeriod)
	defer infoT.Stop()
	for {
		var err error
		select {
		case <-r.Context().Done():
			return
		case <-s.done:
			return
		case m := <-ch:
			err = writeEvent(w, m)
		case <-heartbeat.C:
			_, err = io.WriteString(w, ": keep-alive\n\n")
		case <-infoT.C:
			err = writeEvent(w, encode("info", s.info(r.Context())))
		}
		if err != nil || rc.Flush() != nil {
			return
		}
	}
}

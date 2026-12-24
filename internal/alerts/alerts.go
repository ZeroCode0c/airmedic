// Package alerts holds the alert rules, evaluates them on each monitor sample
// and notifies (desktop notification without a shell, optional webhook).
package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/store"
)

// Cooldown is the minimum time between two firings of the same rule.
const Cooldown = 5 * time.Minute

// MaxLog is how many fired alerts are remembered.
const MaxLog = 100

// Metrics a rule can watch.
var Metrics = []string{"latency", "download", "upload"}

var units = map[string]string{"latency": "ms", "download": "Mbps", "upload": "Mbps"}

// Rule is one alert rule. LastTriggered is runtime state: never sent to the
// dashboard and never saved.
type Rule struct {
	ID            string  `json:"id"`
	Enabled       bool    `json:"enabled"`
	Metric        string  `json:"metric"`
	Condition     string  `json:"condition"` // above | below
	Threshold     float64 `json:"threshold"`
	WebhookURL    string  `json:"webhookUrl,omitempty"`
	LastTriggered int64   `json:"-"` // Unix ms
}

// Config is the set of rules. It is shared by the monitor (evaluation) and the
// dashboard (edits), so every access goes through its methods.
type Config struct {
	mu                   sync.Mutex
	Rules                []Rule `json:"rules"`
	DesktopNotifications bool   `json:"desktopNotifications"`
}

// View is a copy of a Config, safe to read and marshal.
type View struct {
	Rules                []Rule `json:"rules"`
	DesktopNotifications bool   `json:"desktopNotifications"`
}

// Default is the configuration used when there is no alerts.json.
func Default() *Config {
	return &Config{
		Rules: []Rule{
			{ID: "lat-high", Enabled: true, Metric: "latency", Condition: "above", Threshold: 100},
			{ID: "dl-low", Enabled: false, Metric: "download", Condition: "below", Threshold: 5},
		},
		DesktopNotifications: true,
	}
}

// View copies the configuration.
func (c *Config) View() View {
	c.mu.Lock()
	defer c.mu.Unlock()
	return View{Rules: append([]Rule{}, c.Rules...), DesktopNotifications: c.DesktopNotifications}
}

// Add appends a validated rule.
func (c *Config) Add(r Rule) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Rules = append(c.Rules, r)
}

// Toggle enables or disables a rule; false if there is no such rule.
func (c *Config) Toggle(id string, enabled bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.Rules {
		if c.Rules[i].ID == id {
			c.Rules[i].Enabled = enabled
			return true
		}
	}
	return false
}

// Delete removes a rule (no-op if absent).
func (c *Config) Delete(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	kept := c.Rules[:0]
	for _, r := range c.Rules {
		if r.ID != id {
			kept = append(kept, r)
		}
	}
	c.Rules = kept
}

// SetNotifications turns desktop notifications on or off.
func (c *Config) SetNotifications(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.DesktopNotifications = on
}

// ValidateRule checks a rule coming from the API or from disk (decoded JSON).
// Errors are i18n keys: alerts.err.metric|condition|threshold|webhook.
// The threshold may be a number or a numeric string; webhooks must be http(s).
func ValidateRule(input any) (Rule, error) {
	m, _ := input.(map[string]any)
	metric, _ := m["metric"].(string)
	known := false
	for _, k := range Metrics {
		known = known || k == metric
	}
	if !known {
		return Rule{}, errors.New("alerts.err.metric")
	}
	cond, _ := m["condition"].(string)
	if cond != "above" && cond != "below" {
		return Rule{}, errors.New("alerts.err.condition")
	}
	var th float64
	switch v := m["threshold"].(type) {
	case float64:
		th = v
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return Rule{}, errors.New("alerts.err.threshold")
		}
		th = f
	default:
		return Rule{}, errors.New("alerts.err.threshold")
	}
	if math.IsNaN(th) || math.IsInf(th, 0) || th < 0 {
		return Rule{}, errors.New("alerts.err.threshold")
	}
	r := Rule{Metric: metric, Condition: cond, Threshold: th}
	switch w := m["webhookUrl"].(type) {
	case nil:
	case string:
		if w == "" {
			break
		}
		u, err := url.Parse(w)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return Rule{}, errors.New("alerts.err.webhook")
		}
		r.WebhookURL = u.String()
	default:
		return Rule{}, errors.New("alerts.err.webhook")
	}
	return r, nil
}

// Path is where the rules are saved.
func Path() string { return filepath.Join(store.DataDir(), "alerts.json") }

// Load reads alerts.json, dropping invalid rules; no file (or a corrupt one) gives Default().
func Load() *Config {
	data, err := os.ReadFile(Path())
	if err != nil {
		return Default()
	}
	var raw map[string]any
	if json.Unmarshal(data, &raw) != nil {
		return Default()
	}
	cfg := &Config{DesktopNotifications: raw["desktopNotifications"] != false, Rules: []Rule{}}
	rules, _ := raw["rules"].([]any)
	for _, item := range rules {
		r, err := ValidateRule(item)
		if err != nil {
			continue
		}
		m := item.(map[string]any)
		r.ID = fmt.Sprint(m["id"])
		r.Enabled = m["enabled"] != false
		cfg.Rules = append(cfg.Rules, r)
	}
	return cfg
}

// Save writes alerts.json (0600, atomic) without runtime state.
func Save(c *Config) error {
	return store.WriteJSONAtomic(Path(), c.View())
}

// Event is one fired alert.
type Event struct {
	Rule      Rule    `json:"rule"`
	Value     float64 `json:"value"`
	Message   string  `json:"message"`
	Timestamp int64   `json:"timestamp"`
}

// Evaluate returns the offending value, or false when the rule does not fire.
// A latency timeout (-1) is not a latency value and never fires.
func Evaluate(r Rule, bw store.BandwidthPoint, lat store.LatencyPoint) (float64, bool) {
	var v float64
	switch r.Metric {
	case "latency":
		v = lat.Ms
		if v < 0 {
			return 0, false
		}
	case "download":
		v = bw.DownloadMbps
	case "upload":
		v = bw.UploadMbps
	default:
		return 0, false
	}
	if r.Condition == "above" {
		return v, v > r.Threshold
	}
	return v, v < r.Threshold
}

// Notifier delivers an alert. Desktop and Webhook may be nil (no delivery).
type Notifier struct {
	Desktop func(message string)
	Webhook func(url string, e Event)
}

// Alerter evaluates rules and keeps the log of fired alerts (newest first).
type Alerter struct {
	mu     sync.Mutex
	log    []Event
	notify Notifier
}

// New makes an Alerter; pass DefaultNotifier() for real notifications.
func New(n Notifier) *Alerter { return &Alerter{notify: n, log: []Event{}} }

// Log returns a copy of the fired alerts, newest first.
func (a *Alerter) Log() []Event {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]Event{}, a.log...)
}

func formatNum(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// Check evaluates every enabled rule (respecting the cooldown) and notifies.
// The message is machine English, like the TS version (the dashboard renders
// its own translated text from the fields).
func (a *Alerter) Check(c *Config, bw store.BandwidthPoint, lat store.LatencyPoint, now time.Time) []Event {
	ms := now.UnixMilli()
	c.mu.Lock()
	var fired []Event
	desktop := c.DesktopNotifications
	for i := range c.Rules {
		r := &c.Rules[i]
		if !r.Enabled {
			continue
		}
		if r.LastTriggered != 0 && ms-r.LastTriggered < Cooldown.Milliseconds() {
			continue
		}
		v, hit := Evaluate(*r, bw, lat)
		if !hit {
			continue
		}
		u := units[r.Metric]
		r.LastTriggered = ms
		e := Event{
			Rule:      *r,
			Value:     v,
			Message:   fmt.Sprintf("%s is %s%s (%s %s%s)", r.Metric, formatNum(v), u, r.Condition, formatNum(r.Threshold), u),
			Timestamp: ms,
		}
		fired = append(fired, e)
	}
	c.mu.Unlock()
	if len(fired) == 0 {
		return nil
	}
	a.mu.Lock()
	for _, e := range fired {
		a.log = append([]Event{e}, a.log...)
	}
	if len(a.log) > MaxLog {
		a.log = a.log[:MaxLog]
	}
	a.mu.Unlock()
	for _, e := range fired {
		if desktop && a.notify.Desktop != nil {
			go a.notify.Desktop(e.Message)
		}
		if e.Rule.WebhookURL != "" && a.notify.Webhook != nil {
			go a.notify.Webhook(e.Rule.WebhookURL, e)
		}
	}
	return fired
}

// WebhookClient refuses redirects (a webhook must not be bounced to an
// internal address) and gives up after 10 s.
var WebhookClient = &http.Client{
	Timeout: 10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("redirects are not followed")
	},
}

// SendWebhook POSTs the event as JSON. Best effort: the error is only for tests.
func SendWebhook(ctx context.Context, client *http.Client, target string, e Event) error {
	body, _ := json.Marshal(map[string]any{
		"text":      "airmedic: " + e.Message,
		"timestamp": e.Timestamp,
		"metric":    e.Rule.Metric,
		"value":     e.Value,
		"threshold": e.Rule.Threshold,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("webhook answered %d", res.StatusCode)
	}
	return nil
}

// DefaultNotifier sends desktop notifications for this OS and real webhooks.
func DefaultNotifier() Notifier {
	return Notifier{
		Desktop: func(msg string) {
			name, args, env := NotifyCommand(msg)
			runNotify(name, args, env)
		},
		Webhook: func(u string, e Event) {
			_ = SendWebhook(context.Background(), WebhookClient, u, e)
		},
	}
}

package alerts

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/store"
	"pgregory.net/rapid"
)

func rule(m map[string]any) any { return m }

func TestValidateRule(t *testing.T) {
	r, err := ValidateRule(rule(map[string]any{"metric": "latency", "condition": "above", "threshold": "80"}))
	if err != nil || r.Threshold != 80 {
		t.Fatalf("string threshold: %v %v", r, err)
	}
	bad := []struct {
		in   map[string]any
		want string
	}{
		{map[string]any{"metric": "packetLoss", "condition": "above", "threshold": 1.0}, "alerts.err.metric"},
		{map[string]any{"metric": "latency", "condition": "sideways", "threshold": 1.0}, "alerts.err.condition"},
		{map[string]any{"metric": "latency", "condition": "above", "threshold": -1.0}, "alerts.err.threshold"},
		{map[string]any{"metric": "latency", "condition": "above", "threshold": "x"}, "alerts.err.threshold"},
		{map[string]any{"metric": "latency", "condition": "above"}, "alerts.err.threshold"},
		{map[string]any{"metric": "latency", "condition": "above", "threshold": 1.0, "webhookUrl": "javascript:alert(1)"}, "alerts.err.webhook"},
		{map[string]any{"metric": "latency", "condition": "above", "threshold": 1.0, "webhookUrl": "file:///etc/passwd"}, "alerts.err.webhook"},
		{map[string]any{"metric": "latency", "condition": "above", "threshold": 1.0, "webhookUrl": 5.0}, "alerts.err.webhook"},
	}
	for _, c := range bad {
		if _, err := ValidateRule(c.in); err == nil || err.Error() != c.want {
			t.Errorf("%v: got %v, want %s", c.in, err, c.want)
		}
	}
	if _, err := ValidateRule(nil); err == nil {
		t.Error("nil accepted")
	}
	if r, err := ValidateRule(map[string]any{"metric": "upload", "condition": "below", "threshold": 1.0, "webhookUrl": "https://hooks.example/x"}); err != nil || r.WebhookURL == "" {
		t.Errorf("https webhook rejected: %v", err)
	}
}

func TestValidateRuleWebhookIsHTTPOnly(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		u := rapid.String().Draw(t, "url")
		if rapid.Bool().Draw(t, "scheme") {
			u = rapid.SampledFrom([]string{"file", "javascript", "data", "ftp", "gopher", "HTTP", "Https", "http", "https", "ws"}).Draw(t, "s") + ":" + u
		}
		r, err := ValidateRule(map[string]any{"metric": "latency", "condition": "above", "threshold": 1.0, "webhookUrl": u})
		if err != nil || r.WebhookURL == "" {
			return
		}
		lower := strings.ToLower(r.WebhookURL)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
			t.Fatalf("accepted %q as %q", u, r.WebhookURL)
		}
	})
}

func TestEvaluateTimeoutNeverFires(t *testing.T) {
	bw := store.BandwidthPoint{DownloadMbps: 3, UploadMbps: 1}
	for _, cond := range []string{"below", "above"} {
		if _, hit := Evaluate(Rule{Metric: "latency", Condition: cond, Threshold: 10}, bw, store.LatencyPoint{Ms: -1}); hit {
			t.Errorf("timeout fired a %q rule", cond)
		}
	}
	if v, hit := Evaluate(Rule{Metric: "upload", Condition: "below", Threshold: 2}, bw, store.LatencyPoint{}); !hit || v != 1 {
		t.Error("upload below")
	}
}

func TestCheckCooldownAndLog(t *testing.T) {
	var mu sync.Mutex
	var desktop []string
	done := make(chan struct{}, 10)
	a := New(Notifier{Desktop: func(m string) { mu.Lock(); desktop = append(desktop, m); mu.Unlock(); done <- struct{}{} }})
	cfg := &Config{DesktopNotifications: true, Rules: []Rule{{ID: "d", Enabled: true, Metric: "download", Condition: "below", Threshold: 5}}}
	bw := store.BandwidthPoint{DownloadMbps: 3}
	lat := store.LatencyPoint{Ms: 5}
	t0 := time.UnixMilli(1_000_000)
	if n := len(a.Check(cfg, bw, lat, t0)); n != 1 {
		t.Fatalf("first: %d", n)
	}
	if n := len(a.Check(cfg, bw, lat, t0.Add(time.Minute))); n != 0 {
		t.Fatalf("inside cooldown: %d", n)
	}
	if n := len(a.Check(cfg, bw, lat, t0.Add(6*time.Minute))); n != 1 {
		t.Fatalf("after cooldown: %d", n)
	}
	<-done
	<-done
	log := a.Log()
	if len(log) != 2 || log[0].Timestamp < log[1].Timestamp {
		t.Fatalf("log not newest-first: %+v", log)
	}
	if log[0].Message != "download is 3Mbps (below 5Mbps)" {
		t.Fatalf("message %q", log[0].Message)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(desktop) != 2 {
		t.Fatalf("desktop %v", desktop)
	}
}

func TestCheckLogCapAndDisabled(t *testing.T) {
	a := New(Notifier{})
	cfg := &Config{Rules: []Rule{{ID: "x", Enabled: true, Metric: "latency", Condition: "above", Threshold: 1}, {ID: "off", Metric: "latency", Condition: "above", Threshold: 1}}}
	for i := 0; i < MaxLog+20; i++ {
		a.Check(cfg, store.BandwidthPoint{}, store.LatencyPoint{Ms: 50}, time.UnixMilli(int64(i)*Cooldown.Milliseconds()+1))
	}
	log := a.Log()
	if len(log) != MaxLog {
		t.Fatalf("log len %d", len(log))
	}
	for _, e := range log {
		if e.Rule.ID == "off" {
			t.Fatal("disabled rule fired")
		}
	}
}

func TestNotifyCommandNoShell(t *testing.T) {
	evil := `"; rm -rf / #$(id)`
	for _, goos := range []string{"linux", "darwin", "windows"} {
		name, args, env := notifyCommandFor(goos, evil)
		if name == "sh" || name == "bash" || name == "cmd" {
			t.Fatalf("%s uses a shell", goos)
		}
		switch goos {
		case "linux":
			if name != "notify-send" || args[1] != evil {
				t.Fatalf("linux argv %v", args)
			}
		case "darwin":
			if args[len(args)-2] != evil || strings.Contains(strings.Join(args[:len(args)-2], " "), evil) {
				t.Fatalf("darwin: message must be its own argv item: %v", args)
			}
		case "windows":
			if strings.Contains(strings.Join(args, " "), evil) || len(env) != 1 || env[0] != "AIRMEDIC_NOTIFY="+evil {
				t.Fatalf("windows: message must only travel in the environment: %v %v", args, env)
			}
		}
	}
}

func TestWebhook(t *testing.T) {
	var got map[string]any
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
	}))
	defer hook.Close()
	e := Event{Rule: Rule{Metric: "latency", Threshold: 100}, Value: 150, Message: "latency is 150ms (above 100ms)", Timestamp: 42}
	if err := SendWebhook(t.Context(), WebhookClient, hook.URL, e); err != nil {
		t.Fatal(err)
	}
	if got["text"] != "airmedic: latency is 150ms (above 100ms)" || got["value"] != 150.0 || got["metric"] != "latency" {
		t.Fatalf("payload %v", got)
	}

	var internalHit bool
	internal := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { internalHit = true }))
	defer internal.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	if err := SendWebhook(t.Context(), WebhookClient, redirect.URL, e); err == nil {
		t.Fatal("redirect followed")
	}
	if internalHit {
		t.Fatal("redirect target was contacted")
	}
	if WebhookClient.Timeout != 10*time.Second {
		t.Fatal("timeout")
	}
}

func TestLoadSave(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	t.Setenv("AIRMEDIC_HOME", dir)
	if c := Load(); len(c.Rules) != 2 || !c.DesktopNotifications {
		t.Fatal("default when missing")
	}
	cfg := Default()
	cfg.Rules[0].LastTriggered = 123
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "alerts.json"))
	if strings.Contains(string(data), "lastTriggered") || strings.Contains(string(data), "123") {
		t.Fatalf("runtime state saved: %s", data)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(filepath.Join(dir, "alerts.json"))
		if fi.Mode().Perm() != 0o600 {
			t.Fatal("mode")
		}
	}
	_ = os.WriteFile(filepath.Join(dir, "alerts.json"), []byte(`{"rules":[{"id":"a","metric":"bogus"},{"id":"b","metric":"upload","condition":"below","threshold":1}],"desktopNotifications":false}`), 0o600)
	c := Load()
	if len(c.Rules) != 1 || c.Rules[0].ID != "b" || !c.Rules[0].Enabled || c.DesktopNotifications {
		t.Fatalf("%+v", c.View())
	}
	_ = os.WriteFile(filepath.Join(dir, "alerts.json"), []byte(`{nope`), 0o600)
	if len(Load().Rules) != 2 {
		t.Fatal("corrupt → default")
	}
}

func TestConfigEdits(t *testing.T) {
	c := Default()
	if c.Toggle("nope", true) {
		t.Fatal("toggle missing")
	}
	c.Toggle("dl-low", true)
	c.Delete("lat-high")
	c.SetNotifications(false)
	v := c.View()
	if len(v.Rules) != 1 || !v.Rules[0].Enabled || v.DesktopNotifications {
		t.Fatalf("%+v", v)
	}
}

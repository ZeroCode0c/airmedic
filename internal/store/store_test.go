package store

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"pgregory.net/rapid"
)

func useTempHome(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	t.Setenv("AIRMEDIC_HOME", dir)
	return dir
}

func TestTrimKeeps7Days(t *testing.T) {
	now := time.UnixMilli(10_000_000_000)
	pts := []LatencyPoint{
		{Timestamp: now.Add(-HistoryWindow).UnixMilli() - 1},
		{Timestamp: now.Add(-3 * 24 * time.Hour).UnixMilli()},
		{Timestamp: now.UnixMilli()},
	}
	if got := TrimPoints(pts, now); len(got) != 2 {
		t.Fatalf("want 2 points (7-day window, not 24 h), got %d", len(got))
	}
}

func TestTrimProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		now := time.UnixMilli(rapid.Int64Range(HistoryWindow.Milliseconds(), 1<<45).Draw(t, "now"))
		n := rapid.IntRange(0, 400).Draw(t, "n")
		span := HistoryWindow.Milliseconds() * 2
		ts := now.UnixMilli() - span
		pts := make([]LatencyPoint, n)
		for i := range pts {
			ts += rapid.Int64Range(0, span/int64(n+1)+1).Draw(t, "step")
			pts[i] = LatencyPoint{Timestamp: ts, Ms: float64(i)}
		}
		got := TrimPoints(pts, now)
		if len(got) > HardCap {
			t.Fatalf("cap exceeded")
		}
		cutoff := now.Add(-HistoryWindow).UnixMilli()
		for i, p := range got {
			if p.Timestamp <= cutoff {
				t.Fatalf("kept an expired point")
			}
			if i > 0 && got[i-1].Ms >= p.Ms {
				t.Fatalf("order changed")
			}
		}
		// It is a suffix of the input: nothing in the window was dropped.
		if len(got) > 0 && got[len(got)-1] != pts[len(pts)-1] {
			t.Fatalf("newest point lost")
		}
		inWindow := 0
		for _, p := range pts {
			if p.Timestamp > cutoff {
				inWindow++
			}
		}
		if len(got) != min(inWindow, HardCap) {
			t.Fatalf("kept %d, want %d", len(got), min(inWindow, HardCap))
		}
	})
}

func TestTrimHardCap(t *testing.T) {
	now := time.UnixMilli(1 << 42)
	pts := make([]BandwidthPoint, HardCap+10)
	for i := range pts {
		pts[i].Timestamp = now.UnixMilli() - int64(len(pts)-i)
	}
	got := TrimPoints(pts, now)
	if len(got) != HardCap || got[0] != pts[10] {
		t.Fatalf("cap: len %d", len(got))
	}
}

func TestSaveLoadPrivateAtomic(t *testing.T) {
	dir := useTempHome(t)
	now := time.Now()
	h := History{
		Bandwidth: []BandwidthPoint{{Timestamp: now.UnixMilli(), DownloadMbps: 1, UploadMbps: 2}},
		Latency:   []LatencyPoint{{Timestamp: now.UnixMilli(), Ms: 3}},
		TotalRx:   5, TotalTx: 6,
	}
	if err := SaveHistory(h, now); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(filepath.Join(dir, "history.json"))
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("file mode %v", fi.Mode().Perm())
		}
		di, _ := os.Stat(dir)
		if di.Mode().Perm() != 0o700 {
			t.Fatalf("dir mode %v", di.Mode().Perm())
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temp files left behind: %v", entries)
	}
	got := LoadHistory(now)
	if len(got.Bandwidth) != 1 || got.TotalTx != 6 || got.Latency[0].Ms != 3 {
		t.Fatalf("round trip: %+v", got)
	}
}

func TestLoadSurvivesCorruptFiles(t *testing.T) {
	dir := useTempHome(t)
	_ = os.MkdirAll(dir, 0o700)
	write := func(s string) { _ = os.WriteFile(filepath.Join(dir, "history.json"), []byte(s), 0o600) }
	now := time.Now()

	write(`{"bandwidth": "oops", "latency": [{"timestamp": "x"}]}`)
	h := LoadHistory(now)
	if len(h.Bandwidth) != 0 || len(h.Latency) != 0 || h.TotalRx != 0 {
		t.Fatalf("%+v", h)
	}
	write(`{trunc`)
	if h := LoadHistory(now); h.Bandwidth == nil || len(h.Bandwidth) != 0 {
		t.Fatalf("want empty non-nil, got %+v", h)
	}
	write(`{"bandwidth":[{"timestamp":` + itoa(now.UnixMilli()) + `,"downloadMbps":1,"uploadMbps":1},{"timestamp":1}],"totalRx":-5,"totalTx":"7"}`)
	h = LoadHistory(now)
	if len(h.Bandwidth) != 1 || h.TotalRx != 0 || h.TotalTx != 0 {
		t.Fatalf("%+v", h)
	}
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

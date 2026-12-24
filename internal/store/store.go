// Package store keeps the monitor's history on disk: private files (0600 in a
// 0700 directory), written atomically, trimmed to a 7-day window.
package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// HistoryWindow is how long points are kept.
const HistoryWindow = 7 * 24 * time.Hour

// HardCap bounds the number of points kept, whatever the interval.
const HardCap = 150_000

// BandwidthPoint is one throughput sample. Timestamps are Unix milliseconds
// (the dashboard's format).
type BandwidthPoint struct {
	Timestamp    int64   `json:"timestamp"`
	DownloadMbps float64 `json:"downloadMbps"`
	UploadMbps   float64 `json:"uploadMbps"`
}

// LatencyPoint is one ping sample; Ms is -1 when the probe timed out.
type LatencyPoint struct {
	Timestamp int64   `json:"timestamp"`
	Ms        float64 `json:"ms"`
}

func (p BandwidthPoint) Stamp() int64 { return p.Timestamp }
func (p LatencyPoint) Stamp() int64   { return p.Timestamp }

// Stamped is anything with a Unix-ms timestamp.
type Stamped interface{ Stamp() int64 }

// History is what history.json holds.
type History struct {
	Bandwidth []BandwidthPoint `json:"bandwidth"`
	Latency   []LatencyPoint   `json:"latency"`
	TotalRx   uint64           `json:"totalRx"`
	TotalTx   uint64           `json:"totalTx"`
}

// DataDir is $AIRMEDIC_HOME, or ~/.airmedic.
func DataDir() string {
	if d := os.Getenv("AIRMEDIC_HOME"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".airmedic"
	}
	return filepath.Join(home, ".airmedic")
}

// HistoryPath is where the history is saved.
func HistoryPath() string { return filepath.Join(DataDir(), "history.json") }

// TrimPoints drops points at or before now−HistoryWindow (points are in time
// order) and keeps at most HardCap of the newest. It never reorders.
func TrimPoints[T Stamped](points []T, now time.Time) []T {
	cutoff := now.Add(-HistoryWindow).UnixMilli()
	start := 0
	for start < len(points) && points[start].Stamp() <= cutoff {
		start++
	}
	kept := points[start:]
	if len(kept) > HardCap {
		kept = kept[len(kept)-HardCap:]
	}
	return kept
}

// WriteJSONAtomic writes v as JSON to file through a temp file and a rename, so a
// crash never leaves half a file. The file is 0600 and its directory 0700.
func WriteJSONAtomic(file string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	tmp, err := os.CreateTemp(dir, filepath.Base(file)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename
	_ = tmp.Chmod(0o600)     // CreateTemp already uses 0600; Windows has no POSIX modes
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, file); err != nil {
		return fmt.Errorf("save %s: %w", filepath.Base(file), err)
	}
	_ = os.Chmod(file, 0o600)
	return nil
}

// rawHistory accepts anything: a hand-edited or corrupt file must not crash us.
type rawHistory struct {
	Bandwidth json.RawMessage `json:"bandwidth"`
	Latency   json.RawMessage `json:"latency"`
	TotalRx   any             `json:"totalRx"`
	TotalTx   any             `json:"totalTx"`
}

func number(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok
}

func counter(v any) uint64 {
	if f, ok := number(v); ok && f > 0 {
		return uint64(f)
	}
	return 0
}

// LoadHistory reads history.json; a missing or invalid file gives an empty history.
// Invalid points are dropped one by one.
func LoadHistory(now time.Time) History {
	h := History{Bandwidth: []BandwidthPoint{}, Latency: []LatencyPoint{}}
	data, err := os.ReadFile(HistoryPath())
	if err != nil {
		return h
	}
	var raw rawHistory
	if json.Unmarshal(data, &raw) != nil {
		return h
	}
	var bw, lat []map[string]any
	_ = json.Unmarshal(raw.Bandwidth, &bw)
	_ = json.Unmarshal(raw.Latency, &lat)
	for _, p := range bw {
		ts, ok1 := number(p["timestamp"])
		d, ok2 := number(p["downloadMbps"])
		u, ok3 := number(p["uploadMbps"])
		if ok1 && ok2 {
			if !ok3 {
				u = 0
			}
			h.Bandwidth = append(h.Bandwidth, BandwidthPoint{Timestamp: int64(ts), DownloadMbps: d, UploadMbps: u})
		}
	}
	for _, p := range lat {
		ts, ok1 := number(p["timestamp"])
		ms, ok2 := number(p["ms"])
		if ok1 && ok2 {
			h.Latency = append(h.Latency, LatencyPoint{Timestamp: int64(ts), Ms: ms})
		}
	}
	h.Bandwidth = TrimPoints(h.Bandwidth, now)
	h.Latency = TrimPoints(h.Latency, now)
	h.TotalRx, h.TotalTx = counter(raw.TotalRx), counter(raw.TotalTx)
	return h
}

// SaveHistory trims and writes history.json.
func SaveHistory(h History, now time.Time) error {
	h.Bandwidth = TrimPoints(h.Bandwidth, now)
	h.Latency = TrimPoints(h.Latency, now)
	if h.Bandwidth == nil {
		h.Bandwidth = []BandwidthPoint{}
	}
	if h.Latency == nil {
		h.Latency = []LatencyPoint{}
	}
	return WriteJSONAtomic(HistoryPath(), h)
}

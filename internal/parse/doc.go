// Package parse turns the text output of Wi-Fi tools (nmcli, iw, /proc,
// netsh, airport, system_profiler) into data. Every function is pure, so each
// one is tested against captured output in testdata/. These parsers are the
// fallback backend: structured APIs (NetworkManager D-Bus, nl80211) come first.
package parse

import (
	"regexp"
	"strconv"
	"strings"
)

func atoi(s string) *int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return nil
	}
	return &n
}

func ptr[T any](v T) *T { return &v }

func lines(s string) []string { return strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") }

func round1(v float64) float64 {
	if v < 0 {
		return -float64(int64(-v*10+0.5)) / 10
	}
	return float64(int64(v*10+0.5)) / 10
}

var reDBm = regexp.MustCompile(`(-\d+)\s*dBm`)

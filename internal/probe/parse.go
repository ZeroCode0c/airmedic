package probe

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	pingTime    = regexp.MustCompile(`(?i)(?:time|tiempo|zeit|temps|tempo|durée)\s*([=<])\s*([\d.,]+)\s*ms`)
	pingUnixAvg = regexp.MustCompile(`=\s*[\d.]+/([\d.]+)/[\d.]+`)
	pingWinAvg  = regexp.MustCompile(`(?i)=\s*(\d+)\s*ms`)
)

// PingTimes returns every per-reply time in a ping output, in any language
// (`time=12.3 ms`, `tiempo=8ms`, `Zeit=4ms`, `time<1ms` → 1).
func PingTimes(out string) []float64 {
	var times []float64
	for _, m := range pingTime.FindAllStringSubmatch(out, -1) {
		v, err := strconv.ParseFloat(strings.Replace(m[2], ",", ".", 1), 64)
		if err != nil {
			continue
		}
		if m[1] == "<" && v > 1 {
			v = 1
		} else if m[1] == "<" {
			v = min(v, 1)
		}
		times = append(times, v)
	}
	return times
}

// PingAverage is the summary average of a ping output (unix min/avg/max, or the
// localized Windows "Minimum = 10ms, Maximum = 14ms, Average = 12ms" line),
// falling back to the mean of the replies. Rounded to whole ms.
func PingAverage(out string) (float64, bool) {
	if m := pingUnixAvg.FindStringSubmatch(out); m != nil {
		v, _ := strconv.ParseFloat(m[1], 64)
		return float64(int(v + 0.5)), true
	}
	var summary string
	for _, l := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		if len(pingWinAvg.FindAllString(l, -1)) >= 3 {
			summary = l
		}
	}
	if summary != "" {
		all := pingWinAvg.FindAllStringSubmatch(summary, -1)
		v, _ := strconv.Atoi(all[len(all)-1][1])
		return float64(v), true
	}
	if t := PingTimes(out); len(t) > 0 {
		var sum float64
		for _, x := range t {
			sum += x
		}
		return float64(int(sum/float64(len(t)) + 0.5)), true
	}
	return 0, false
}

// pingArgs: macOS -W is in milliseconds, Linux in seconds, Windows -w in ms.
func pingArgs(goos, host string, count, timeoutS int) []string {
	c, t := strconv.Itoa(count), strconv.Itoa(timeoutS)
	switch goos {
	case "windows":
		return []string{"-n", c, "-w", strconv.Itoa(timeoutS * 1000), host}
	case "darwin":
		return []string{"-c", c, "-W", strconv.Itoa(timeoutS * 1000), host}
	}
	if strings.Contains(host, ":") {
		return []string{"-6", "-c", c, "-W", t, host}
	}
	return []string{"-c", c, "-W", t, host}
}

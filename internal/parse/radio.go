package parse

import (
	"regexp"
	"strconv"
	"strings"
)

// ProcNetWireless parses /proc/net/wireless; dBm per interface.
func ProcNetWireless(out string) map[string]int {
	res := map[string]int{}
	re := regexp.MustCompile(`^\s*([^\s:]+):\s+\S+\s+[-\d.]+\.?\s+(-?\d+)\.?`)
	for _, line := range lines(out) {
		m := re.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		level, _ := strconv.Atoi(m[2])
		if level > 63 { // some drivers report an unsigned byte (192 = -64 dBm)
			level -= 256
		}
		if level < 0 {
			res[m[1]] = level
		}
	}
	return res
}

// IwLink is `iw dev <iface> link`.
type IwLink struct {
	SSID    string
	Signal  *int
	FreqMHz *int
	Bitrate string
}

var (
	reIwSSID = regexp.MustCompile(`(?m)^\s*SSID:\s*(.+)$`)
	reIwSig  = regexp.MustCompile(`signal:\s*(-?\d+)\s*dBm`)
	reIwFreq = regexp.MustCompile(`freq:\s*(\d+)`)
	reIwRate = regexp.MustCompile(`tx bitrate:\s*([\d.]+\s*\S+)`)
)

func ParseIwLink(out string) IwLink {
	var l IwLink
	if m := reIwSSID.FindStringSubmatch(out); m != nil {
		l.SSID = strings.TrimSpace(m[1])
	}
	if m := reIwSig.FindStringSubmatch(out); m != nil {
		l.Signal = atoi(m[1])
	}
	if m := reIwFreq.FindStringSubmatch(out); m != nil {
		l.FreqMHz = atoi(m[1])
	}
	if m := reIwRate.FindStringSubmatch(out); m != nil {
		l.Bitrate = m[1]
	}
	return l
}

// FreqToChannel gives the Wi-Fi channel of a centre frequency; 0 = unknown.
func FreqToChannel(mhz int) int {
	switch {
	case mhz == 2484:
		return 14
	case mhz >= 2412 && mhz <= 2472:
		return (mhz - 2407) / 5
	case mhz >= 5160 && mhz <= 5885:
		return (mhz - 5000) / 5
	case mhz >= 5955 && mhz <= 7115:
		return (mhz - 5950) / 5
	}
	return 0
}

// BandOf is "2.4", "5", "6" or "". The frequency wins (6 GHz channels reuse low numbers).
func BandOf(channel, freqMHz int) string {
	if freqMHz > 0 {
		switch {
		case freqMHz < 3000:
			return "2.4"
		case freqMHz < 5925:
			return "5"
		}
		return "6"
	}
	if channel <= 0 {
		return ""
	}
	if channel <= 14 {
		return "2.4"
	}
	return "5"
}

// Survey is one channel of `iw dev <iface> survey dump`. Counters are cumulative
// since the driver started; two reads a moment apart give the current share.
type Survey struct {
	FreqMHz                      int
	NoiseDBm                     *int
	ActiveMs, BusyMs, RxMs, TxMs *int64
}

var (
	reSurveyHdr = regexp.MustCompile(`(?m)^Survey data from .*$`)
	reFreq      = regexp.MustCompile(`frequency:\s*(\d+)`)
)

func num64(block, pattern string) *int64 {
	m := regexp.MustCompile(pattern).FindStringSubmatch(block)
	if m == nil {
		return nil
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

// IwSurveyDump returns the entry marked [in use], or the one at freqMHz when
// freqMHz > 0; nil if there is none or it lacks active/busy time.
func IwSurveyDump(out string, freqMHz int) *Survey {
	for _, b := range reSurveyHdr.Split(out, -1) {
		fm := reFreq.FindStringSubmatch(b)
		if fm == nil {
			continue
		}
		f, _ := strconv.Atoi(fm[1])
		if (freqMHz > 0 && f != freqMHz) || (freqMHz <= 0 && !strings.Contains(b, "[in use]")) {
			continue
		}
		s := &Survey{
			FreqMHz:  f,
			ActiveMs: num64(b, `channel active time:\s*(\d+)`),
			BusyMs:   num64(b, `channel busy time:\s*(\d+)`),
			RxMs:     num64(b, `channel receive time:\s*(\d+)`),
			TxMs:     num64(b, `channel transmit time:\s*(\d+)`),
		}
		if n := regexp.MustCompile(`noise:\s*(-?\d+)\s*dBm`).FindStringSubmatch(b); n != nil {
			s.NoiseDBm = atoi(n[1])
		}
		if s.ActiveMs == nil || s.BusyMs == nil {
			return nil
		}
		return s
	}
	return nil
}

// ChannelBusyPct is busy/active since the driver started (nil if active is 0).
func ChannelBusyPct(s Survey) *float64 {
	if s.ActiveMs == nil || s.BusyMs == nil || *s.ActiveMs <= 0 {
		return nil
	}
	return ptr(round1(float64(*s.BusyMs) / float64(*s.ActiveMs) * 100))
}

// ChannelBusyDelta is the busy share between two surveys of the same channel.
func ChannelBusyDelta(a, b Survey) *float64 {
	if a.ActiveMs == nil || b.ActiveMs == nil || a.BusyMs == nil || b.BusyMs == nil {
		return nil
	}
	active, busy := *b.ActiveMs-*a.ActiveMs, *b.BusyMs-*a.BusyMs
	if active <= 0 || busy < 0 || busy > active {
		return nil
	}
	return ptr(round1(float64(busy) / float64(active) * 100))
}

// Station is `iw dev <iface> station dump` (the AP we are associated with).
type Station struct {
	TxPackets, TxRetries, TxFailed, RxPackets *int64
	SignalDBm, SignalAvgDBm                   *int
	TxBitrate, RxBitrate                      *float64 // MBit/s
}

var reStation = regexp.MustCompile(`(?m)^Station `)

func numF(block, pattern string) *float64 {
	m := regexp.MustCompile(pattern).FindStringSubmatch(block)
	if m == nil {
		return nil
	}
	f, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return nil
	}
	return &f
}

func IwStationDump(out string) *Station {
	if !reStation.MatchString(out) {
		return nil
	}
	s := &Station{
		TxPackets: num64(out, `tx packets:\s*(\d+)`),
		TxRetries: num64(out, `tx retries:\s*(\d+)`),
		TxFailed:  num64(out, `tx failed:\s*(\d+)`),
		RxPackets: num64(out, `rx packets:\s*(\d+)`),
		TxBitrate: numF(out, `tx bitrate:\s*([\d.]+)`),
		RxBitrate: numF(out, `rx bitrate:\s*([\d.]+)`),
	}
	if m := regexp.MustCompile(`(?m)^\s*signal:\s*(-?\d+)`).FindStringSubmatch(out); m != nil {
		s.SignalDBm = atoi(m[1])
	}
	if m := regexp.MustCompile(`(?m)^\s*signal avg:\s*(-?\d+)`).FindStringSubmatch(out); m != nil {
		s.SignalAvgDBm = atoi(m[1])
	}
	return s
}

// MinRetryPackets is how many frames must be sent between two dumps before a
// retry rate means anything.
const MinRetryPackets = 20

// RetryRatePct is retries per transmitted packet (%) between two dumps; nil
// with too little traffic or a counter missing or reset.
func RetryRatePct(before, after Station) *float64 {
	if before.TxPackets == nil || after.TxPackets == nil || before.TxRetries == nil || after.TxRetries == nil {
		return nil
	}
	packets := *after.TxPackets - *before.TxPackets
	retries := *after.TxRetries - *before.TxRetries
	if packets < MinRetryPackets || retries < 0 {
		return nil
	}
	return ptr(round1(float64(retries) / float64(packets) * 100))
}

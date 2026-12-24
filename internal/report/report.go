package report

import "github.com/ZeroCode0c/airmedic/internal/measure"

// ReportSchema is the version of the `doctor --json` format; --compare refuses others.
const ReportSchema = 1

type Neighbor struct {
	Channel   int  `json:"channel"`
	SignalDBm *int `json:"signalDbm"` // nil when unknown
}

type DNSBench struct {
	Server   string          `json:"server"` // IP, or "system"
	Provider string          `json:"provider"`
	Stats    measure.Latency `json:"stats"`
	Failures int             `json:"failures"`
}

type Wifi struct {
	SSID           string             `json:"ssid"`
	Iface          string             `json:"iface"`
	Band           string             `json:"band"` // "2.4", "5", "6" or ""
	Channel        int                `json:"channel"`
	Security       string             `json:"security"`
	BSSID          string             `json:"bssid"`
	Radio          string             `json:"radio"` // bitrate / phy mode, free text
	SignalDBm      measure.M[int]     `json:"signalDbm"`
	NoiseDBm       measure.M[int]     `json:"noiseDbm"`
	ChannelBusyPct measure.M[float64] `json:"channelBusyPct"`
	RetryRatePct   measure.M[float64] `json:"retryRatePct"`
	Neighbors      []Neighbor         `json:"neighbors"` // nil when the platform cannot scan
}

type Congestion struct {
	Level    string   `json:"level"` // low | medium | high | unknown
	Count    int      `json:"count"`
	Weighted *float64 `json:"weighted"`
}

type Network struct {
	LocalIP      string                     `json:"localIP"`
	Gateway      string                     `json:"gateway"`
	GatewayICMP  measure.M[measure.Latency] `json:"gatewayLatency"`
	GatewayTCP   measure.M[measure.Latency] `json:"gatewayTcp"`
	InternetICMP measure.M[measure.Latency] `json:"internetLatency"`
	InternetTCP  measure.M[measure.Latency] `json:"internetTcp"`
	DNS          []DNSServer                `json:"dns"`
}

type DNSServer struct {
	Address  string `json:"address"`
	Provider string `json:"provider"`
}

type Speed struct {
	Download        float64                    `json:"download"` // Mbps, 0 = failed
	Upload          float64                    `json:"upload"`
	IdleLatency     measure.M[measure.Latency] `json:"idleLatency"`
	DownloadLatency measure.M[measure.Latency] `json:"downloadLatency"` // under load: bufferbloat
	UploadLatency   measure.M[measure.Latency] `json:"uploadLatency"`
}

type Severity string

const (
	Critical Severity = "critical"
	Warn     Severity = "warn"
	Info     Severity = "info"
)

type Confidence string

const (
	High   Confidence = "high"
	Medium Confidence = "medium"
	Low    Confidence = "low"
)

// Finding is one conclusion. Code is stable (machine output, --compare) and is the
// i18n key "doctor.f.<code>"; Evidence holds the numbers that led to it.
type Finding struct {
	Code       string         `json:"code"`
	Severity   Severity       `json:"severity"`
	Confidence Confidence     `json:"confidence"`
	Evidence   map[string]any `json:"evidence"`
}

type Report struct {
	Schema     int        `json:"schema"`
	Version    string     `json:"version"`
	CreatedAt  string     `json:"createdAt"` // RFC 3339
	Platform   string     `json:"platform"`  // runtime.GOOS
	Deep       bool       `json:"deep"`
	Wifi       Wifi       `json:"wifi"`
	Congestion Congestion `json:"congestion"`
	Network    Network    `json:"network"`
	DNSBench   []DNSBench `json:"dnsBench"` // nil unless --deep
	Speed      *Speed     `json:"speed"`    // nil with --no-speed
	Findings   []Finding  `json:"findings"`
}

# Architecture

**English** · [Español](ARCHITECTURE.es.md)

This document explains how airmedic gets its data, how it turns data into a diagnosis, and where it
is going. It is written for contributors and for anyone who wants to check the reasoning behind a
finding.

## The problem: depending on tools made for humans

Version 1 (Node.js) got almost everything by running system tools and parsing their text:
`nmcli`, `iw`, `ping`, `netsh`, `networksetup`, `system_profiler`. That has three costs.

- **Fragile.** The output changes with the language and the version. Windows translates `netsh`
  field names ("Signal" becomes "Señal"), `ping` prints `time=`, `tiempo=` or `Zeit=`, and Apple
  removed `airport` in macOS 14.4 without a replacement on the command line.
- **Lossy.** Tools round and transform for humans. `nmcli` reports a signal percentage, not dBm.
  Retry counters and channel busy time are simply not printed by the common tools.
- **Ambiguous failures.** An empty string from a tool can mean "not installed", "no permission",
  "timed out" or "the driver doesn't support it". Version 1 turned several of those into numbers:
  an unknown signal became 0 dBm ("Excellent"), and a router that ignored ping counted as fast.

## The decision: rewrite in Go

Three paths were considered:

| Option | For | Against |
|--------|-----|---------|
| Keep Node, add a native helper binary speaking JSON | Smallest change | Two languages, two builds, a protocol to version |
| Keep Node, call native APIs through FFI (`koffi`) | One language | Netlink and Objective-C through FFI are awkward and brittle |
| **Rewrite in Go** | One static binary per OS; mature libraries for netlink (`mdlayher/wifi`), D-Bus (`godbus`), ICMP (`x/net/icmp`) and Windows syscalls (`x/sys/windows`); `embed` for the dashboard; easy to package with Nix | Rewriting the server, i18n and tests |

The project was young enough that the rewrite was cheap, so Go won. The Svelte dashboard did not
change; it is built once and embedded with `go:embed`.

## Layers

```
acquisition (per platform)  →  measure.M[T]  →  experiments  →  diag.Diagnose  →  findings  →  CLI / JSON / dashboard
```

### 1. Acquisition

Each platform tries its backends in order, best first. Text tools are the last resort.

| Data | Linux | macOS | Windows |
|------|-------|-------|---------|
| Identity, scan | NetworkManager (D-Bus) → `nmcli` → nl80211 BSS | `airport` → `system_profiler` → `networksetup` / `ipconfig` | `netsh` |
| Signal | nl80211 StationInfo → `/proc/net/wireless` → `iw link` → NM percentage (*estimated*) | `airport` / `system_profiler` | `netsh` percentage (*estimated*) |
| Channel busy, noise | nl80211 survey → `iw survey dump` | — | — |
| Retries | nl80211 station counters (two reads) → `iw station dump` | — | — |
| Passwords | NM `GetSecrets` (polkit) → `nmcli` | `security` (Keychain) | `netsh … key=clear` |
| Route, counters, ARP | `/proc/net/{route,dev,arp}` → `ip` | `route`, `netstat`, `arp` | `route print`, `netstat`, `arp` |
| DNS config | `/run/systemd/resolve/resolv.conf`, `/etc/resolv.conf` → `resolvectl`; set via NM D-Bus `Update` + `Reapply` → `nmcli` | `scutil`, `networksetup` | PowerShell / `ipconfig`, `netsh` |
| Latency | Own ICMP echo on an unprivileged datagram socket (`udp4`) → `ping` binary; own TCP connect timing | same | same |
| DNS timing | Own queries with `net.Resolver` pointed at each server | same | same |

Every source has a stable name (`networkmanager`, `nl80211`, `nmcli`, `iw`, `proc`, `icmp`, `ping`,
`tcp`, `netsh`, `airport`, `system_profiler`…).

Changing DNS over D-Bus reads the connection's settings *and secrets* before calling `Update`.
That way the Wi-Fi password is never dropped, and `Reapply` changes DNS without disconnecting.

### 2. Measurements

Every value is a `measure.M[T]`:

| Kind | Meaning |
|------|---------|
| `measured` | Straight from the radio, the kernel or the network |
| `estimated` | Derived; `basis` says how (e.g. "NetworkManager signal % mapped to dBm") |
| `unavailable` | No value, cause unknown |
| `unsupported` | The driver, OS or backend cannot provide it |
| `denied` | Not enough permissions (polkit, macOS Location, administrator) |
| `timeout` | The target or the backend did not answer in time |
| `failed` | Acquisition error (a tool crashed, output did not parse) |
| `skipped` | Not attempted (`--no-speed`, not `--deep`, not on Wi-Fi) |

Each measurement also records `source`, `method` (`StationInfo`, `udp4 echo`, `tcp connect :53`,
`survey delta 1s`…), when it was taken and how long it took.

`SameOrigin(a, b)` tells whether two measurements were obtained the same way, so `compare` can
warn when a difference reflects the method and not the network.

### 3. Experiments

Some questions need a controlled experiment rather than a single reading:

- **Latency under load (bufferbloat).** TCP connect time to `1.1.1.1:443` is sampled while idle,
  then while downloading, then while uploading, always with the same probe. Only an increase
  counts.
- **DNS comparison.** The system resolver is timed against 1.1.1.1, 8.8.8.8 and 9.9.9.9 with random
  names, so caches do not help. NXDOMAIN counts as an answer.
- **Radio counters.** Channel survey and station counters are read twice, about one second apart,
  during the download when there is one. Absolute counters since the driver started say little.

ICMP and TCP are **kept as separate measurements** and never substituted for each other. They
test different hypotheses: a router that drops ping but accepts a TCP connection is filtering,
not down. A network that answers ping but blocks TCP 443 points at a firewall, a proxy or a captive
portal.

### 4. Diagnosis

`diag.Diagnose(report) []Finding` is a **pure function**: no I/O, no clock, no randomness. That is
what makes `analyze` work: a saved report, from any machine, gives the same findings again, and a
new version of the rules can be tested against old reports. A property test checks that
serialising a report and diagnosing it again changes nothing.

A finding is:

```json
{ "code": "gateway_icmp_filtered", "severity": "info", "confidence": "high",
  "evidence": { "gateway": "192.0.2.1", "tcpMs": 4.6 } }
```

- **`code`** is stable. It is the key for translations (`doctor.f.<code>`, `.why`, `.fix`) and
  for `compare`.
- **`confidence`** goes down when an input was estimated or a method was missing.
- **Skipped** measurements never produce findings.

All thresholds live in one table (`diag.T`) so they can be reviewed and argued about.

### 5. Rendering

The CLI, `--json` and the dashboard only render. No rule reads translated text, and no renderer
decides anything.

## Capabilities are discovered, not assumed

What a machine can measure depends on its driver, not only on its OS. Some Linux drivers give no
channel survey and keep their retry counters at zero. airmedic reports those as `unsupported`,
not as a clean 0 %. A Windows driver may expose retries through `WLAN_PHY_FRAME_STATISTICS`.
`airmedic capabilities` prints the status, source and method of each measurement on the current
machine.

## Report format

`doctor --json` writes schema 1 (`internal/report`). The rules:

- **Unknown fields are ignored**, and unknown measurement kinds load as `unavailable`. Reports from
  newer versions still load.
- **`measured` or `estimated` without a value loads as `unavailable`.**
- **Any other schema number is refused** with `compare.err.schema`. A format change bumps the
  number.

## Package map

| Package | Role |
|---------|------|
| `cmd/airmedic` | Wires real implementations into the CLI |
| `internal/cli` | Cobra commands; renders from data, tested with fakes |
| `internal/measure` | `M[T]`, kinds, latency statistics |
| `internal/report` | Report schema 1 types |
| `internal/wifi`, `internal/parse` | Wi-Fi backends per platform; parsers for tool output |
| `internal/netinfo`, `internal/dnsconf`, `internal/lan` | Routes and counters, DNS read/set, LAN devices |
| `internal/probe`, `internal/speedtest` | ICMP, TCP, DNS probes, latency under load; Cloudflare speed test |
| `internal/diag` | `Collect`, `Diagnose`, `Compare`, `Capabilities` |
| `internal/monitor`, `internal/store`, `internal/alerts`, `internal/server` | Live monitor, history, alerts, HTTP/SSE dashboard server |
| `internal/term`, `i18n` | Terminal output, QR, clipboard; catalogs and language resolution |
| `internal/execx` | Runs fallback tools: never through a shell, always with a timeout |
| `webui` | The embedded dashboard |

## Roadmap

**Next**
- **Windows backend on the Native Wifi API** (`wlanapi.dll` through `x/sys/windows`): real RSSI,
  PHY statistics including retries, scans without parsing `netsh`.
- **macOS backend on CoreWLAN** through cgo. Reading the SSID needs Location permission, which in
  practice means a signed app bundle; until then the text fallbacks stay.
- **Testing on real Macs and Windows PCs.** Today those platforms are only tested against captured
  output.

**Future work (not started)**
- **A corpus of anonymised reports** from real problems, used as regression tests for the rules:
  each report with its known cause.
- **Probabilistic inference.** Replace fixed thresholds with P(H | E) ∝ P(E | H)·P(H) over possible
  causes H (interference, distance, router overload, ISP, DNS…). Each finding would then carry a
  real probability instead of a coarse confidence.
- **Active diagnosis.** Choose the next experiment by its expected information gain per unit of
  cost (time, data used), instead of always running the same sequence.

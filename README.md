# airmedic

**English** · [Español](README.es.md)

[![ci](https://github.com/ZeroCode0c/airmedic/actions/workflows/ci.yml/badge.svg)](https://github.com/ZeroCode0c/airmedic/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/ZeroCode0c/airmedic.svg)](https://pkg.go.dev/github.com/ZeroCode0c/airmedic)
![Go 1.26+](https://img.shields.io/badge/go-1.26%2B-00ADD8)
![Linux | macOS | Windows](https://img.shields.io/badge/platform-Linux%20%7C%20macOS%20%7C%20Windows-lightgrey)
[![MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)

**A Wi-Fi doctor for developers: it measures your link, your router, your connection and your DNS, tells you where a problem is and how sure it is, and shows it all in the terminal or in a local dashboard.**

airmedic started as a fork of [tomymaritano/devwifi](https://github.com/tomymaritano/devwifi), with thanks to its author for the original tool. Version 2 is a rewrite in Go (see [CHANGELOG.md](CHANGELOG.md) and [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)).

- **One static binary.** No Node.js, no runtime; the Svelte dashboard is embedded in it.
- **Data from the source, not from screen scraping.** On Linux it talks to NetworkManager over D-Bus and to the kernel over nl80211, reads `/proc`, and sends its own ICMP, TCP and DNS probes. Text tools (`nmcli`, `iw`, `ping`, `netsh`…) are only a fallback.
- **Every number says where it came from.** Each value is *measured*, *estimated* (and how), or missing with a reason: *not supported* by the driver, *permission denied*, *timed out*, *failed* or *skipped*. A missing value is never shown as a number.
- **A diagnosis, not a list of numbers.** `doctor` tells apart a router that ignores ping from one that is down, Wi-Fi latency from ISP latency, interference from distance, and slow DNS from slow internet. Each finding has a severity, a confidence level and the evidence behind it.
- **Reproducible.** `doctor --json` saves a report. `analyze` re-runs the diagnosis on it, and `compare` shows what changed between two reports.
- **Safe by default.** The dashboard listens only on `127.0.0.1` and needs a per-run token; `doctor` never reads your Wi-Fi password.

> Screenshots are pending; the examples below are text output with demo data.

## Install

### Nix / NixOS

```bash
nix run github:ZeroCode0c/airmedic -- doctor
```

As a flake input (NixOS or Home Manager):

```nix
inputs.airmedic = {
  url = "github:ZeroCode0c/airmedic";
  inputs.nixpkgs.follows = "nixpkgs";
};
# …
home.packages = [ inputs.airmedic.packages.${pkgs.stdenv.hostPlatform.system}.default ];
```

The package embeds the dashboard. `ping` and `iw` are bundled as fallbacks; NetworkManager comes from your system.

### From source

You need Go 1.26+, and Node.js 20+ for the dashboard.

```bash
git clone https://github.com/ZeroCode0c/airmedic
cd airmedic
make build                 # builds the dashboard, embeds it, writes bin/airmedic
make install               # copies it to ~/.local/bin (PREFIX=… to change)
```

`go install github.com/ZeroCode0c/airmedic/cmd/airmedic@latest` also works, but `go install` cannot build the Svelte dashboard. The CLI is complete; `monitor` then shows a "dashboard not built" page.

### Docker

```bash
docker compose up -d --build
docker compose logs airmedic-monitor   # shows the dashboard link with its token
```

The container runs only the monitor, with `network_mode: host` so it sees the host's traffic. Its data is kept in the `airmedic-data` volume. Wi-Fi details (signal, passwords, networks) are not available inside the container, but bandwidth, latency, history and alerts are.

### Platform support

| OS | Status | Data sources |
|----|--------|--------------|
| **Linux** | Tested on real hardware | NetworkManager (D-Bus) for identity, scan, secrets and DNS. nl80211 for real signal in dBm, bitrate, retries and channel survey. `/proc/net/{wireless,route,dev,arp}`. Unprivileged ICMP sockets. Fallbacks: `nmcli`, `iw`, `ping`, `ip`. |
| **macOS** | Builds and passes fixture tests; **not tested on a real Mac** | `airport` if present, then `system_profiler`, `networksetup`, `ipconfig`, `security`. macOS 14.4 removed `airport`, and the SSID may be hidden unless the terminal has Location permission. |
| **Windows** | Builds and passes fixture tests; **not tested on a real PC** | `netsh` (localized output is parsed); signal is *estimated* from the percentage Windows reports. Reading passwords and changing DNS need an administrator terminal. |

Run `airmedic capabilities` to see what your machine can measure. It depends on the driver, not just the OS: some Wi-Fi drivers give no channel survey or no retry counters.

## Usage

| Command | What it does |
|---------|--------------|
| `airmedic doctor` | Full diagnosis: connection, radio, router, internet, speed, DNS, and findings |
| `airmedic doctor --deep` | Also measures latency under load (bufferbloat), compares DNS resolvers and reads radio counters |
| `airmedic doctor --no-speed` | Skip the speed test |
| `airmedic doctor --json > report.json` | Save the report as JSON (always English) |
| `airmedic doctor --compare before.json` | Diagnose now and compare with an earlier report |
| `airmedic compare <before.json> <after.json> [--json]` | Compare two saved reports offline |
| `airmedic analyze <report.json> [--json]` | Re-run the diagnosis on a saved report, possibly from another machine |
| `airmedic explain [code]` | What a finding means and what to do; without a code, list them all |
| `airmedic capabilities [--json]` | What this machine can measure, and how |
| `airmedic signal` | Signal strength in dBm with a quality bar |
| `airmedic speed` | Download/upload test against Cloudflare |
| `airmedic watch [-i 2]` | Live stats in the terminal |
| `airmedic monitor [-p 3142] [-i 5] [--host 127.0.0.1] [--ping-host 1.1.1.1] [--no-open]` | Local web dashboard with history and alerts (`ui` is an alias) |
| `airmedic pass [network] [-c]` | Password of the current or a saved network; `-c` copies it |
| `airmedic qr [network]` | QR code that phones scan to join the network |
| `airmedic list` | Saved Wi-Fi profiles |
| `airmedic dns [show]` | DNS servers in use |
| `airmedic dns set <primary> [secondary]` | Use these DNS servers on the active connection |
| `airmedic dns fix` | Switch to Cloudflare (`1.1.1.1` / `1.0.0.1`) |
| `airmedic dns reset` | Back to the servers from DHCP |
| `airmedic lang [code] [--reset]` | Show, change or forget the interface language |

`--no-lang-prompt` works anywhere on the command line and skips the first-run language question.

### Example

```
$ airmedic doctor --deep --no-speed

  airmedic doctor — full network diagnostic
  ────────────────────────────────────────────────

  Connection
  Network              HomeOffice
  Security             WPA2

  Signal
  Strength             -58 dBm (Good)
  Noise                not supported (the driver reports no noise floor)
  Channel              36 (5 GHz)
  Congestion           Low — 1 other network on this channel · score 0.6

  Network
  Router (ping)        3.9 ms · jitter 0.4 ms · loss 0 %
  Router (TCP)         4.6 ms · jitter 1.1 ms · loss 0 %
  Internet (ping)      19.8 ms · jitter 1.7 ms · loss 0 %
  Internet (TCP)       21.2 ms · jitter 2.9 ms · loss 0 %

  DNS resolvers
  System               92.4 ms · 0 unanswered
  Cloudflare 1.1.1.1   18.3 ms · 0 unanswered

  Findings
  ⚠ Warnings
    Slow DNS (92.4 ms)
      The system resolver takes 92.4 ms while 1.1.1.1 answers in 18.3 ms.
      → Switch with airmedic dns set 1.1.1.1.
      confidence: high · evidence: best=1.1.1.1, bestMs=18.3, systemMs=92.4
```

### What `doctor` diagnoses

`airmedic explain` lists every finding code. They fall into these families:

| Family | Findings | How |
|--------|----------|-----|
| Reachability | no gateway; router silent, unreachable or only filtering ping; internet unreachable, filtering ping, or blocking TCP (firewall, proxy, captive portal) | ICMP and TCP are measured separately. "Unreachable" needs both to fail; if only one fails, airmedic says which and lowers its confidence. |
| Where latency and loss come from | slow Wi-Fi link, local loss, latency or loss added upstream, high latency | It compares the router hop with the internet hop. |
| Radio | weak signal, low SNR, busy channel, retries from distance or from interference, congested channel, 2.4 GHz band | Uses real dBm from nl80211 where available. Neighbours are weighted by their signal and channel overlap, not just counted. Channel busy time and retry rate come from driver counters when the driver has them. |
| Load | bufferbloat on download or upload, slow download, speed test failed | `--deep` measures latency while saturating the link and compares it with idle latency. The same probe is used in both cases. |
| DNS | no DNS, failing, unreliable or slow resolver | `--deep` times the system resolver against 1.1.1.1, 8.8.8.8 and 9.9.9.9. If your resolver is a local forwarder (Tailscale MagicDNS, a router, a Pi-hole), the advice is to change its upstream, not to replace it. Replacing it would break your private names. |

Every finding carries a stable `code`, a severity (`critical`, `warn`, `info`), a confidence (`high`, `medium`, `low`) and the numbers that led to it.

### Web dashboard

```
$ airmedic monitor

  airmedic monitor — continuous network monitoring

  Dashboard   http://127.0.0.1:3142/auth?token=…
  Interval    every 5s
  Storage     ~/.airmedic/history.json
```

The browser opens the `/auth?token=…` link, which sets a cookie for this run. Pages:

- **Dashboard**: live bandwidth and latency charts.
- **History**: 1h, 6h, 24h or 7d, exportable as CSV or JSON.
- **Networks**: saved networks, reveal passwords, QR codes.
- **DNS**: change the DNS servers.
- **Devices**: devices seen on your LAN.
- **Alerts**: rules with desktop notifications and webhooks, delivered live.

`--host 0.0.0.0` makes the dashboard reachable from your network. Anyone with the token link can then read your saved Wi-Fi passwords and change your DNS, so read [SECURITY.md](SECURITY.md) first.

### REST API

Every endpoint needs the session cookie or `Authorization: Bearer <token>`.

```
GET  /api/status           Current stats
GET  /api/networks         Saved Wi-Fi networks
GET  /api/password/{name}  Password of a network
GET  /api/dns              Current DNS servers
POST /api/dns              Change DNS { primary, secondary } or { reset: true }
GET  /api/devices          Devices on the local network
GET  /api/alerts           Alert configuration
POST /api/alerts           Add, toggle or delete alert rules
GET  /api/alerts/log       Recent alert events
GET  /api/history?range=   History (1h, 6h, 24h, 7d)
SSE  /events               Live event stream (history, tick, info, alert)
```

## Environment variables

| Variable | Meaning | Default |
|----------|---------|---------|
| `AIRMEDIC_LANG` | Interface language for one run (`en`, `es`) | saved choice, then the system language |
| `AIRMEDIC_HOME` | Where history and alerts are stored | `~/.airmedic` |
| `AIRMEDIC_TOKEN` | Fixed dashboard token instead of a random one | random per run |
| `XDG_CONFIG_HOME` | The language choice is saved in `$XDG_CONFIG_HOME/airmedic/config.json` | `~/.config` |
| `NO_COLOR` / `FORCE_COLOR` | Disable / force colours | colours only on a terminal |
| `AIRMEDIC_HW_TEST` | `1` runs the tests that need real Wi-Fi hardware | off |

## Security

The dashboard can read every saved Wi-Fi password and change your DNS. That is why it binds to `127.0.0.1`, requires a random token for each run, checks the `Host` and `Origin` headers and sends a strict CSP. External tools are always run without a shell. The speed test talks to `speed.cloudflare.com` and the probes reach `1.1.1.1` and the public resolvers. Nothing else leaves your machine unless you configure a webhook. Details and how to report a vulnerability: [SECURITY.md](SECURITY.md).

## Languages

The CLI and the dashboard are available in **English** and **Spanish**. The language is chosen in this order:

1. `AIRMEDIC_LANG`.
2. The saved choice (`airmedic lang es`).
3. The system language (`LC_ALL`, `LC_MESSAGES`, `LANG`).
4. English.

On the first run in a terminal, airmedic asks which one you want. Machine output (`--json`, the API) stays in English.

### Adding a language

1. Copy `i18n/en.json` (CLI) and `web/src/lib/i18n/en.json` (dashboard) to `<code>.json`, for example `fr.json`.
2. Translate the values, keep the keys and the `{variables}`, and set `_meta.name` to the language's own name.
3. Run `make test`. It checks that every catalog has the same keys, variables and plural forms, and that every key the code uses exists.
4. Optionally add a `README.<code>.md`.

## Development

```bash
make build      # dashboard + binary in bin/airmedic
make test       # go test ./...
make check      # gofmt, vet for Linux/macOS/Windows, race tests, dashboard check, build (what CI runs)
make cross      # binaries for linux, darwin and windows in dist/
```

How it is built and why: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md). How to contribute: [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE). Original work © Tomy Maritano; fork and rewrite © ZeroCode0c.

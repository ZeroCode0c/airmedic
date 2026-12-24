# airmedic

**English** · [Español](README.es.md)

[![ci](https://github.com/ZeroCode0c/airmedic/actions/workflows/ci.yml/badge.svg)](https://github.com/ZeroCode0c/airmedic/actions/workflows/ci.yml)
![Node 20+](https://img.shields.io/badge/node-20%2B-blue)
![Linux | macOS | Windows](https://img.shields.io/badge/platform-Linux%20%7C%20macOS%20%7C%20Windows-lightgrey)
[![MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)

**A developer CLI to diagnose, inspect, monitor and share your Wi-Fi: signal, passwords, QR codes, DNS, speed and a live dashboard, using the tools your OS already has.**

This is a fork of [tomymaritano/devwifi](https://github.com/tomymaritano/devwifi), with thanks to its author for the original tool. The fork fixes a set of security problems and bugs (see [CHANGELOG.md](CHANGELOG.md)), adds English and Spanish, and adds tests and CI.

- **No extra tools.** It reads what `nmcli`, `netsh`, `networksetup` and `security` already know.
- **Real numbers.** Signal in dBm, latency, download and upload speed, channel congestion from the networks around you.
- **Share Wi-Fi with a QR code** in the terminal or the dashboard, generated locally.
- **Live monitoring** in the terminal (`watch`) or in a web dashboard (`monitor`) with history, alerts and exports.
- **Safe by default.** The dashboard listens only on `127.0.0.1` and requires a per-run token.

> Screenshots are pending; the examples below are text output with demo data.

## Install

This fork is not published on npm. Install it from source (Node.js 20 or newer):

```bash
git clone https://github.com/ZeroCode0c/airmedic
cd airmedic
make install    # npm ci in the root and in web/
make build      # builds the dashboard and the CLI
npm link        # puts `airmedic` on your PATH
```

### Requirements by OS

| OS | Needs | Notes |
|----|-------|-------|
| **Linux** | NetworkManager (`nmcli`); `iw` optional | Reading passwords may ask for polkit/root. |
| **macOS** | `networksetup`, `security`, `system_profiler` (built in) | Apple removed the `airport` tool in macOS 14.4; airmedic falls back to `system_profiler`. The SSID may be hidden unless the terminal has Location permission. **macOS support is not tested on real hardware by this fork.** |
| **Windows** | `netsh` (built in) | Reading passwords and changing DNS need an administrator terminal. |

## Usage

| Command | What it does |
|---------|--------------|
| `airmedic pass [network] [-c, --copy]` | Show the password of the current or a saved network; `--copy` puts it on the clipboard |
| `airmedic qr [network]` | QR code that phones scan to join the network |
| `airmedic list` | Saved Wi-Fi profiles (only Wi-Fi, not Ethernet or VPNs) |
| `airmedic signal` | Signal strength in dBm with a quality bar |
| `airmedic speed` | Download/upload speed test against Cloudflare |
| `airmedic dns` | Current DNS servers |
| `airmedic dns set <primary> [secondary]` | Use the given DNS servers |
| `airmedic dns fix` | Switch to Cloudflare (`1.1.1.1` / `1.0.0.1`) |
| `airmedic dns reset` | Go back to automatic DNS (from DHCP) |
| `airmedic doctor [--no-speed] [--json]` | Full diagnostic: connection, signal, latency, speed, DNS and warnings |
| `airmedic monitor [-p 3142] [-i 5] [--host 127.0.0.1] [--no-open]` | Web dashboard with continuous monitoring |
| `airmedic ui` | Alias of `monitor`, same options |
| `airmedic watch [-i 2]` | Live stats in the terminal with sparklines |
| `airmedic lang [code \| --reset]` | Show, change or forget the interface language |

`--no-lang-prompt` works with any command and skips the first-run language question.

### Examples

```
$ airmedic pass "CoffeeShop_5G" --copy

  Network  CoffeeShop_5G
  Password guest1234

  Copied to clipboard ✓
```

```
$ airmedic doctor --no-speed

  airmedic doctor — full network diagnostic
  ────────────────────────────────────────────────

  Connection
  Network        HomeOffice
  Password       Ho********ce
  Security       WPA2

  Signal
  Strength       -52 dBm (Good)
  Channel        36 (5 GHz)
  Congestion     Low — 2 networks on nearby channels

  Network
  Local IP       192.168.1.42
  Gateway        192.168.1.1
  Latency        8 ms

  DNS
  Server         1.1.1.1 (Cloudflare)

  ✓ No issues detected
```

`doctor --json` prints the same data as JSON (always in English) for scripts.

### Web dashboard

```
$ airmedic monitor

  airmedic monitor — continuous network monitoring

  Dashboard   http://127.0.0.1:3142/auth?token=…
  Interval    every 5s
  Storage     ~/.airmedic/history.json
```

The browser opens the `/auth?token=…` link, which sets a cookie for this run. Without it, the API and the live stream answer `401`, including `/api/status`. Pages:

- **Dashboard**: live bandwidth and latency charts.
- **History**: 1h / 6h / 24h / 7d, exportable as CSV or JSON.
- **Networks**: saved networks, reveal passwords, QR codes.
- **DNS**: switch between Cloudflare, Google, Quad9, OpenDNS or custom servers.
- **Devices**: devices seen in the ARP table of your network.
- **Alerts**: rules with desktop notifications and webhooks.

`--host 0.0.0.0` makes the dashboard reachable from other devices on your network. Anyone with the token link can then read your saved Wi-Fi passwords and change your DNS; read [SECURITY.md](SECURITY.md) first.

### REST API

All endpoints need the session cookie.

```
GET  /api/status           Current stats
GET  /api/networks         Saved Wi-Fi networks
GET  /api/password/:name   Password of a network
GET  /api/dns              Current DNS servers
POST /api/dns              Change DNS { primary, secondary }
GET  /api/devices          Devices on the local network
GET  /api/alerts           Alert configuration
POST /api/alerts           Add, toggle or delete alert rules
GET  /api/alerts/log       Recent alert events
GET  /api/history?range=   History (1h, 6h, 24h, 7d)
SSE  /events               Live event stream
```

### Docker

The container runs only the monitor. Wi-Fi tools such as `nmcli` are not available inside it, so `signal`, `pass`, `qr` and the Networks page do not work there; bandwidth, latency, history and alerts do.

```bash
docker compose up -d --build
docker compose logs airmedic-monitor   # shows the dashboard link with its token
```

It uses `network_mode: host` so it sees the host's traffic, listens on the host's `127.0.0.1:3142`, and keeps its data in the `airmedic-data` volume.

## Environment variables

| Variable | Meaning | Default |
|----------|---------|---------|
| `AIRMEDIC_LANG` | Interface language for one run (`en`, `es`) | saved choice, then the system language |
| `AIRMEDIC_HOME` | Where history and alerts are stored | `~/.airmedic` |
| `XDG_CONFIG_HOME` | The language choice is saved in `$XDG_CONFIG_HOME/airmedic/config.json` | `~/.config` |

## Security

The dashboard can read every saved Wi-Fi password and change your DNS, so it binds to `127.0.0.1` and requires a random token for each run. The speed test talks to `speed.cloudflare.com`; nothing else leaves your machine unless you configure a webhook. Details and how to report a vulnerability: [SECURITY.md](SECURITY.md).

## Languages

The CLI and the dashboard are available in **English** and **Spanish**. The language is chosen in this order: `AIRMEDIC_LANG`, the saved choice (`airmedic lang es`), the system language (`LC_ALL`, `LC_MESSAGES`, `LANG`), then English. On the first run in a terminal, airmedic asks which one you want.

Machine output (`--json`, the API) stays in English.

### Adding a language

1. Copy `i18n/en.json` (CLI) and `web/src/lib/i18n/en.json` (dashboard) to `<code>.json`, for example `fr.json`.
2. Translate the values, keep the keys and the `{variables}`, and set `_meta.name` to the language's own name.
3. Run `make test`: it checks that every catalog has the same keys and variables.
4. Optionally add a `README.<code>.md`.

## Development

```bash
make install   # dependencies
make test      # unit tests (vitest)
make check     # typecheck + tests + dashboard check + build (what CI runs)
npm run dev -- doctor     # run the CLI from source
npm run dev:web           # dashboard dev server (proxies to a running monitor)
```

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE). Original work © Tomy Maritano; fork changes © ZeroCode0c.

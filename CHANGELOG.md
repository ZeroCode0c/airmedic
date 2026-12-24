# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

## [2.0.0] - 2026-12-23

A rewrite in Go. The commands and the dashboard stay; how the data is obtained and what is done
with it changed. See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

### Changed
- airmedic is one static Go binary with the dashboard embedded; it no longer needs Node.js.
- On Linux, data comes from NetworkManager over D-Bus, the kernel over nl80211, `/proc` and
  airmedic's own ICMP, TCP and DNS probes; `nmcli`, `iw`, `ping` and `ip` are only fallbacks.
- Every value says how it was obtained: measured, estimated (with its basis), or missing because it
  is unsupported, denied, timed out, failed or was skipped. A missing value is never shown as a
  number.
- `doctor` gives findings with a stable code, severity, confidence and evidence instead of a list
  of warnings, and its JSON report has a versioned schema (1).
- Congestion weights each nearby access point by its signal and channel overlap instead of counting
  every one equally; a single strong neighbour on the channel is no longer "medium".
- Latency is reported with median, p90, jitter and loss instead of a single average.
- `dns set`, `fix` and `reset` go through NetworkManager over D-Bus, keeping the connection's
  secrets and applying the change without disconnecting (`nmcli` is the fallback).

### Added
- `doctor --deep`: latency under load on download and upload (bufferbloat), a DNS resolver
  comparison, and channel busy time and retry rate from the driver where it has them.
- `doctor --compare <report.json>`, and `compare <before> <after>` to compare saved reports offline,
  warning when a metric was measured differently in each.
- `analyze <report.json>` re-runs the diagnosis on a saved report; the engine is pure, so the result
  is reproducible on any machine.
- `explain [code]` and `capabilities [--json]`.
- Reachability that tells a router filtering ping from one that is down, and an internet that
  blocks TCP (firewall, proxy, captive portal) from one that is unreachable.
- DNS advice that recognises Tailscale MagicDNS and local forwarders and suggests changing their
  upstream instead of replacing them; `dns set` warns when Tailscale handles DNS.
- Alerts reach the dashboard live over SSE, not only on reconnect.
- `Authorization: Bearer` for the API, and `AIRMEDIC_TOKEN` to fix the token.
- Builds for Linux, macOS and Windows (`make cross`); the Nix flake now uses `buildGoModule`.

### Fixed
- A router that did not answer ping was treated as fast (`-1 ms` passed the "slow gateway" check).
- `doctor` read and printed (masked) the Wi-Fi password; it no longer reads it at all.
- A failed read of the traffic counters showed a fake spike when they came back.

### Removed
- The Node.js runtime and the npm package.

## [1.0.0] - 2026-12-23

First release of this fork of [tomymaritano/devwifi](https://github.com/tomymaritano/devwifi).

### Security
- The dashboard listened on all interfaces and answered with `Access-Control-Allow-Origin: *`, so any website you visited or any device on your network could read every saved Wi-Fi password and change your DNS. It now binds to `127.0.0.1` by default (`--host` to change it), requires a random per-run token (cookie set by `/auth?token=…`) on every API call and on the event stream, and checks the `Host` and `Origin` headers.
- Path traversal in the dashboard's static file serving allowed reading any file on disk.
- The QR endpoint sent the network name and password to a third-party QR API; QR codes are now generated locally.
- A malformed JSON body crashed the server; bodies are now size-limited and validated (DNS addresses, alert rules, webhook URLs).
- Desktop notifications and opening the browser went through a shell; they now run without one.
- History and alert files are written atomically with `0600` permissions.

### Fixed
- The built dashboard (`web/dist`) was left out of the npm package because npm used `web/.gitignore`.
- Linux: signal was always `0 dBm` and reported as "Excellent" (hard-coded `wlan0` and the removed `iwconfig`).
- Linux: security type and BSSID were never detected because `nmcli` escapes colons.
- Linux: `list` showed Ethernet, Docker and VPN connections next to Wi-Fi profiles.
- Linux: passwords were looked up by SSID instead of by connection name.
- macOS: `ping -W` is in milliseconds there, so latency always failed.
- Windows: ping output was not parsed on non-English systems.
- DNS on systemd-resolved showed the `127.0.0.53` stub instead of the real servers.
- `dns fix` kept the DHCP servers next to the new ones (`ignore-auto-dns`).
- Bandwidth double-counted Docker, bridge and VPN interfaces.
- The channel congestion heuristic was backwards; it now counts the networks on overlapping channels.
- QR codes broke on SSIDs or passwords containing `; , : \ "`.
- The speed test had no timeouts and could hang forever.
- The dashboard history was duplicated after the live connection reconnected.
- "Recent alerts" showed the oldest alerts instead of the newest.
- History was kept for 7 days but only 24 hours of points were stored.
- A non-numeric `--interval` created a 1 ms busy loop.
- `ui` used a different port than the one documented.

### Added
- Nix flake: `nix run github:ZeroCode0c/airmedic`.
- English and Spanish for the CLI and the dashboard (`airmedic lang`, `AIRMEDIC_LANG`, first-run prompt, `--no-lang-prompt`).
- `qr [network]`, `dns set`, `dns reset`, `doctor --no-speed` and `doctor --json`, `monitor --host` and `--no-open`.
- `AIRMEDIC_HOME` to choose where data is stored.
- Unit tests for every parser and for the dashboard server's security, CI on Linux, macOS and Windows.
- LICENSE, CONTRIBUTING, SECURITY, issue templates and a Docker image that builds everything itself.

[Unreleased]: https://github.com/ZeroCode0c/airmedic/compare/v2.0.0...main
[2.0.0]: https://github.com/ZeroCode0c/airmedic/compare/82621c4...v2.0.0
[1.0.0]: https://github.com/ZeroCode0c/airmedic/commits/82621c4

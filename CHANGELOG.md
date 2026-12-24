# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

First release of this fork of [tomymaritano/devwifi](https://github.com/tomymaritano/devwifi).

### Security
- The dashboard listened on all interfaces and answered with `Access-Control-Allow-Origin: *`, so any website you visited or any device on your network could read every saved Wi-Fi password and change your DNS. It now binds to `127.0.0.1` by default (`--host` to change it), requires a random per-run token (cookie set by `/auth?token=…`) on every API call and on the event stream, and checks the `Host` and `Origin` headers.
- Path traversal in the dashboard's static file serving allowed reading any file on disk.
- The QR endpoint sent the network name and password to a third-party QR API; QR codes are now generated locally.
- A malformed JSON body crashed the server; bodies are now size-limited and validated (DNS addresses, alert rules, webhook URLs).
- Desktop notifications and opening the browser went through a shell; they now run without one.
- History and alert files are written atomically with `0600` permissions.

### Fixed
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
- English and Spanish for the CLI and the dashboard (`airmedic lang`, `AIRMEDIC_LANG`, first-run prompt, `--no-lang-prompt`).
- `qr [network]`, `dns set`, `dns reset`, `doctor --no-speed` and `doctor --json`, `monitor --host` and `--no-open`.
- `AIRMEDIC_HOME` to choose where data is stored.
- Unit tests for every parser and for the dashboard server's security, CI on Linux, macOS and Windows.
- LICENSE, CONTRIBUTING, SECURITY, issue templates and a Docker image that builds everything itself.

[Unreleased]: https://github.com/ZeroCode0c/airmedic/commits/main

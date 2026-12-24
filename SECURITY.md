# Security

## Supported versions

Only the latest commit on `main` receives security fixes.

## Reporting a vulnerability

Please report it **privately** through
[GitHub Security Advisories](https://github.com/ZeroCode0c/airmedic/security/advisories/new),
not as a public issue. Expect a first answer within 7 days. Include the command, the OS and how to
reproduce it, with real passwords, SSIDs and IPs replaced by placeholders.

## Security model

airmedic is a local tool that reads sensitive data, so it is worth knowing exactly what it does.

**What it can read and change**
- `pass`, `qr` and the dashboard read saved Wi-Fi passwords through the OS: NetworkManager over
  D-Bus (`GetSecrets`, falling back to `nmcli`), `security` on macOS, `netsh` on Windows. The OS
  decides who may read them: on Linux polkit may ask, on macOS the Keychain may prompt, on Windows
  it needs an administrator terminal. `doctor` never reads passwords.
- `dns set`, `dns fix` and `dns reset` change the DNS of the active connection. On Linux they go
  through NetworkManager over D-Bus and keep the connection's other settings and secrets.
- External tools are only fallbacks. They are always run directly, with an argument list and a
  timeout, never through a shell.

**The dashboard (`monitor` / `ui`)**
- It exposes the same powers over HTTP: listing networks, revealing passwords, changing DNS and
  scanning the local network.
- It binds to `127.0.0.1` by default, so only programs on your machine can reach it.
- Each run generates a random token (or uses `AIRMEDIC_TOKEN`). The link printed at start
  (`/auth?token=…`) sets an `HttpOnly`, `SameSite=Strict` cookie. Scripts can send
  `Authorization: Bearer <token>` instead. Every API call and the event stream require one of the
  two, so other local users and websites you visit cannot use the API. The random token changes on
  every restart.
- Requests whose `Host` header is not the address it listens on are rejected (DNS rebinding), and
  state-changing requests must come from the dashboard's own origin (cross-site
  `Sec-Fetch-Site` is refused too). There is no CORS. Responses carry a strict Content Security
  Policy, request bodies are limited to 64 KiB, and static files are served from the embedded
  filesystem, so no path can reach the disk.
- `--host 0.0.0.0` (or a LAN address) makes it reachable from your network. Traffic is **plain HTTP**:
  anyone who can see that traffic or who gets the token link can read your passwords and change your
  DNS. Only do this on a network you trust, and stop the monitor when you are done.
- In Docker, the token is printed in the container logs; whoever can read those logs can use it.

**Stored data**
- History and alert rules live in `~/.airmedic/` (or `$AIRMEDIC_HOME`), written with `0600` permissions.
  They contain bandwidth and latency samples and alert rules, including webhook URLs, but no passwords.
- The language choice lives in `$XDG_CONFIG_HOME/airmedic/config.json`.

**Network traffic**
- `speed` and `doctor` download from and upload to `speed.cloudflare.com`, and probe `1.1.1.1`
  (ICMP and TCP 443). `doctor --deep` also sends DNS queries for random names under `example.com`
  to 1.1.1.1, 8.8.8.8 and 9.9.9.9.
- QR codes are generated locally; the password never leaves your machine.
- Alert webhooks send the alert text (metric, value, threshold) to the URL you configure, and only then.
  Only `http(s)` URLs are accepted, redirects are not followed, and the request times out after 10 s.

**Reports**
- `doctor --json` reports contain your SSID, BSSID, local and gateway IPs and DNS servers, but no
  password. Review them before sharing one in an issue.

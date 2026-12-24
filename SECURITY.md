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
- It reads saved Wi-Fi passwords through the OS (`nmcli`, `security`, `netsh`). The OS decides who may
  read them: on Linux it may ask polkit, on macOS the Keychain may prompt, on Windows it needs an
  administrator terminal.
- `dns set`, `dns fix` and `dns reset` change the system DNS configuration.

**The dashboard (`monitor` / `ui`)**
- It exposes the same powers over HTTP: listing networks, revealing passwords, changing DNS and
  scanning the local network.
- It binds to `127.0.0.1` by default, so only programs on your machine can reach it.
- Each run generates a random token. The link printed at start (`/auth?token=…`) sets an
  `HttpOnly`, `SameSite=Strict` cookie; every API call and the event stream require it, so other
  local users and websites you visit cannot use the API. The token changes on every restart.
- Requests whose `Host` header is not the address it listens on are rejected (DNS rebinding), and
  state-changing requests must come from the dashboard's own origin. There is no CORS.
- `--host 0.0.0.0` (or a LAN address) makes it reachable from your network. Traffic is **plain HTTP**:
  anyone who can see that traffic or who gets the token link can read your passwords and change your
  DNS. Only do this on a network you trust, and stop the monitor when you are done.
- In Docker, the token is printed in the container logs; whoever can read those logs can use it.

**Stored data**
- History and alert rules live in `~/.airmedic/` (or `$AIRMEDIC_HOME`), written with `0600` permissions.
  They contain bandwidth and latency samples and alert rules, including webhook URLs, but no passwords.
- The language choice lives in `$XDG_CONFIG_HOME/airmedic/config.json`.

**Network traffic**
- `speed` and `doctor` download from and upload to `speed.cloudflare.com` and ping `1.1.1.1`.
- QR codes are generated locally; the password never leaves your machine.
- Alert webhooks send the alert text (metric, value, threshold) to the URL you configure, and only then.

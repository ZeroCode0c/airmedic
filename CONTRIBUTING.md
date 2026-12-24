# Contributing

Thanks for helping. Issues and pull requests are welcome in English or Spanish.

## Setup

You need Go 1.26 or newer and `make`. Node.js 20+ is only needed to build the dashboard.

```bash
git clone https://github.com/ZeroCode0c/airmedic
cd airmedic
make check     # gofmt, vet for Linux/macOS/Windows, race tests, dashboard check, build: what CI runs
```

| Target | What it does |
|--------|--------------|
| `make build` | Builds the dashboard, embeds it and writes `bin/airmedic` |
| `make test` / `make test-race` | `go test ./...` (with `-race`) |
| `make vet` | `go vet` for Linux, macOS and Windows |
| `make cross` | Release binaries for linux, darwin and windows in `dist/` |
| `make web` | Only the dashboard (copied into `webui/dist/`) |

Without `make web`, Go still builds: `webui` falls back to a placeholder page.

For the dashboard, start a monitor (`./bin/airmedic monitor --no-open`) and open the printed link
once so the browser gets the session cookie. Then run `npm --prefix web run dev`; Vite proxies
`/api`, `/auth` and `/events` to port 3142.

How the code is organised and why: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Testing without touching your real data

- `AIRMEDIC_HOME=$(mktemp -d)` keeps history and alerts out of `~/.airmedic`.
- `XDG_CONFIG_HOME=$(mktemp -d)` keeps the language choice out of your config.
- `AIRMEDIC_LANG=es` forces a language for one run.
- `AIRMEDIC_HW_TEST=1 go test ./internal/wifi -run HW -v` runs the checks that need a real Wi-Fi
  card. No other test needs network access, root, NetworkManager or Wi-Fi hardware.
- `dns set`, `dns fix` and `dns reset` change your real DNS configuration; test them on a machine
  you can fix.

## Rules

- **Bug fixes come with a regression test.** Parsers are tested against captured tool output in the
  package's `testdata/`. Add the output that broke, keeping its exact bytes (Windows output is CRLF)
  and replacing SSIDs, MACs and IPs with fake ones. Where a property holds for every input, write a
  property test with `pgregory.net/rapid`.
- **Never commit real data**: passwords, SSIDs, MAC addresses, public or home IPs, hostnames.
- **No shell, ever.** Fallback tools run through `internal/execx`, with an argument list and a
  timeout. All I/O takes a `context.Context`.
- **A missing value is never a number.** Return a `measure.M` with the right kind (`unsupported`,
  `denied`, `timeout`, `failed`, `skipped`) and a reason; set `Source` and `Method`.
- **`diag.Diagnose` stays pure**: no I/O, no clock. New finding codes go in `diag.Codes`, with
  `doctor.f.<code>`, `.why` and `.fix` in every catalog.
- **Platform code** goes in `_linux.go`, `_darwin.go` and `_windows.go` files; `make vet` must pass
  for all three.
- **User-facing text goes through i18n**, in every catalog: `i18n/*.json` for the CLI and
  `web/src/lib/i18n/*.json` for the dashboard. The tests check that all catalogs have the same
  keys, variables and plural forms, and that every key used in the Go code exists. Machine output
  (`--json`, the API) stays in English.
- **Docs in both languages**: if you change `README.md` or `docs/ARCHITECTURE.md`, change the
  `.es.md` too.
- Add a line to `CHANGELOG.md` under `[Unreleased]`.

## Adding a language

1. Copy `i18n/en.json` and `web/src/lib/i18n/en.json` to `<code>.json`.
2. Translate the values; keep keys and `{variables}`; set `_meta.name`.
3. Run `make test`.

## Commits

[Conventional Commits](https://www.conventionalcommits.org/) in English and in the imperative:
`fix(linux): read signal from nl80211`, `feat: add dns reset`, `docs: …`, `test: …`, `ci: …`.

## Releases

Versions follow SemVer. To release, move the `[Unreleased]` section of `CHANGELOG.md` to
`[x.y.z] - YYYY-MM-DD`, update `VERSION` (the Nix flake reads it), and tag `vx.y.z`.

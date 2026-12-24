# Contributing

Thanks for helping. Issues and pull requests are welcome in English or Spanish.

## Setup

You need Node.js 20 or newer and `make`.

```bash
git clone https://github.com/ZeroCode0c/airmedic
cd airmedic
make install
make check     # typecheck + tests + dashboard check + build: what CI runs
```

Run the CLI from source with `npm run dev -- <command>`, for example `npm run dev -- doctor --no-speed`.
For the dashboard, start a monitor (`npm run dev -- monitor --no-open`), open the printed link once so the
browser gets the session cookie, then run `npm run dev:web`; Vite proxies `/api` and `/events` to port 3142.

## Testing without touching your real data

- `AIRMEDIC_HOME=$(mktemp -d)` keeps history and alerts out of `~/.airmedic`.
- `XDG_CONFIG_HOME=$(mktemp -d)` keeps the language choice out of your config.
- `AIRMEDIC_LANG=es` forces a language for one run.
- `dns set`, `dns fix` and `dns reset` change your real DNS configuration; test them on a machine you can fix.

## Rules

- **Bug fixes come with a regression test.** Parsers live in `src/utils/parse.ts` and are tested against
  captured tool output in `tests/`; add the output that broke (with fake SSIDs, MACs and IPs).
- **Never commit real data**: passwords, SSIDs, MAC addresses, public or home IPs, hostnames.
- **User-facing text goes through i18n**, in every catalog: `i18n/*.json` for the CLI and
  `web/src/lib/i18n/*.json` for the dashboard. The tests check that all catalogs have the same keys and
  variables. Machine output (`--json`, the API) stays in English.
- **Docs in both languages**: if you change `README.md`, change `README.es.md` too.
- Add a line to `CHANGELOG.md` under `[Unreleased]`.

## Adding a language

1. Copy `i18n/en.json` and `web/src/lib/i18n/en.json` to `<code>.json`.
2. Translate the values; keep keys and `{variables}`; set `_meta.name`.
3. Run `make test`.

## Commits

[Conventional Commits](https://www.conventionalcommits.org/) in English and in the imperative:
`fix(linux): read signal from /proc/net/wireless`, `feat: add dns reset`, `docs: …`, `test: …`, `ci: …`.

## Releases

Versions follow SemVer. To release, move the `[Unreleased]` section of `CHANGELOG.md` to
`[x.y.z] - YYYY-MM-DD`, bump `package.json`, and tag `vx.y.z`.

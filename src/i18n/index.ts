import { readFileSync, existsSync, mkdirSync, writeFileSync, renameSync, rmSync, readdirSync } from 'fs';
import { homedir } from 'os';
import { join, dirname } from 'path';
import { fileURLToPath } from 'url';
import { createInterface } from 'readline';

type Entry = string | { one: string; other: string };
type Catalog = Record<string, Entry>;

// Catalogs live in <repo>/i18n, two levels up from both src/i18n and dist/i18n.
export const CATALOG_DIR = join(dirname(fileURLToPath(import.meta.url)), '..', '..', 'i18n');
const BASE = 'en';
const cache = new Map<string, Catalog>();
let active = BASE;

export function loadCatalog(code: string): Catalog {
  let cat = cache.get(code);
  if (!cat) {
    try {
      cat = JSON.parse(readFileSync(join(CATALOG_DIR, `${code}.json`), 'utf-8')) as Catalog;
    } catch {
      cat = {};
    }
    cache.set(code, cat);
  }
  return cat;
}

export function available(): string[] {
  try {
    return readdirSync(CATALOG_DIR)
      .filter(f => /^[a-z]{2}\.json$/.test(f))
      .map(f => f.slice(0, 2))
      .sort((a, b) => (a === BASE ? -1 : b === BASE ? 1 : a.localeCompare(b)));
  } catch {
    return [BASE];
  }
}

export function languageName(code: string): string {
  const n = loadCatalog(code)['_meta.name'];
  return typeof n === 'string' ? n : code;
}

/** "es_AR.UTF-8", "es-MX", "ES" → "es"; "C", "POSIX", unknown → "". */
export function match(tag: string | undefined): string {
  if (!tag) return '';
  const code = tag.trim().toLowerCase().split(/[_.@-]/)[0];
  if (!code || code === 'c' || code === 'posix') return '';
  return available().includes(code) ? code : '';
}

export function setLanguage(code: string): void {
  active = available().includes(code) ? code : BASE;
}

export function getLanguage(): string {
  return active;
}

/** Translate `key`, replacing `{name}` placeholders; plural entries pick by `n`. */
export function t(key: string, vars: Record<string, string | number> = {}): string {
  let entry = loadCatalog(active)[key] ?? loadCatalog(BASE)[key];
  if (entry === undefined) return key;
  if (typeof entry === 'object') entry = Number(vars.n) === 1 ? entry.one : entry.other;
  return entry.replace(/\{(\w+)\}/g, (m, name: string) => (name in vars ? String(vars[name]) : m));
}

// ── Persistence ────────────────────────────────────────────────────

export function configFile(): string {
  const base = process.env.XDG_CONFIG_HOME || join(homedir(), '.config');
  return join(base, 'airmedic', 'config.json');
}

function readConfig(): Record<string, unknown> {
  try {
    return JSON.parse(readFileSync(configFile(), 'utf-8')) as Record<string, unknown>;
  } catch {
    return {};
  }
}

function writeConfig(cfg: Record<string, unknown>): void {
  const file = configFile();
  mkdirSync(dirname(file), { recursive: true, mode: 0o700 });
  const tmp = `${file}.${process.pid}.tmp`;
  writeFileSync(tmp, JSON.stringify(cfg, null, 2) + '\n', { mode: 0o600 });
  renameSync(tmp, file);
}

export function saveLanguage(code: string): void {
  writeConfig({ ...readConfig(), lang: code });
}

export function resetLanguage(): void {
  const cfg = readConfig();
  delete cfg.lang;
  if (Object.keys(cfg).length === 0) {
    if (existsSync(configFile())) rmSync(configFile());
  } else {
    writeConfig(cfg);
  }
}

export type Origin = 'env' | 'config' | 'system' | 'default';

export function systemLanguage(): string {
  const env = process.env;
  const tag = [env.LC_ALL, env.LC_MESSAGES, env.LANG].find(v => v && v.trim());
  return match(tag);
}

export function resolve(): { code: string; origin: Origin } {
  const fromEnv = match(process.env.AIRMEDIC_LANG);
  if (fromEnv) return { code: fromEnv, origin: 'env' };
  const saved = readConfig().lang;
  const fromCfg = typeof saved === 'string' ? match(saved) : '';
  if (fromCfg) return { code: fromCfg, origin: 'config' };
  const sys = systemLanguage();
  if (sys) return { code: sys, origin: 'system' };
  return { code: BASE, origin: 'default' };
}

/**
 * Ask for the language once, on the first interactive run. Never asks
 * without a TTY on stdin and stderr, or when a language is already chosen.
 */
export async function firstRunPrompt(
  input: NodeJS.ReadableStream = process.stdin,
  output: NodeJS.WritableStream = process.stderr,
  interactive = Boolean(process.stdin.isTTY && process.stderr.isTTY),
): Promise<void> {
  const { origin } = resolve();
  if (!interactive || origin === 'env' || origin === 'config') return;

  const langs = available();
  const suggested = systemLanguage() || BASE;
  setLanguage(suggested);
  const rl = createInterface({ input, terminal: false });
  // The async iterator buffers lines, so typed-ahead or piped answers are not lost.
  const lines = rl[Symbol.asyncIterator]();
  try {
    output.write(`${t('lang.welcome')}\n`);
    langs.forEach((c, i) => {
      output.write(`  ${i + 1}) ${languageName(c)} (${c})${c === suggested ? '  ←' : ''}\n`);
    });
    for (let attempt = 0; attempt < 3; attempt++) {
      output.write(t('lang.choose', { max: langs.length, def: languageName(suggested) }));
      const next = await lines.next();
      if (next.done) break; // EOF
      const answer = String(next.value).trim();
      const pick = pickLanguage(answer, langs, suggested);
      if (pick) {
        setLanguage(pick);
        saveLanguage(pick);
        output.write(`${t('lang.saved', { name: languageName(pick), file: configFile() })}\n\n`);
        return;
      }
      output.write(`${t('lang.invalid')}\n`);
    }
  } finally {
    rl.close();
  }
  setLanguage(suggested); // use the suggestion without saving: ask again next time
}

export function pickLanguage(answer: string, langs: string[], suggested: string): string {
  const a = answer.trim().toLowerCase();
  if (!a) return suggested;
  const n = Number(a);
  if (Number.isInteger(n) && n >= 1 && n <= langs.length) return langs[n - 1];
  return langs.find(c => c === a || languageName(c).toLowerCase() === a) ?? '';
}

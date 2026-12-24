// Minimal i18n for the dashboard. Catalogs are flat JSON files; English is the
// base and fallback. Use `$t('key', { var })` in components and `translate()` in
// plain TypeScript.
import { derived, get, writable } from 'svelte/store';
import en from './en.json';
import es from './es.json';

type Plural = { one: string; other: string };
type Entry = string | Plural;
type Catalog = Record<string, Entry>;
export type Vars = Record<string, string | number>;

export const catalogs: Record<string, Catalog> = { en, es };
export const STORAGE_KEY = 'airmedic.lang';

export function available(): { code: string; name: string }[] {
  return Object.entries(catalogs).map(([code, c]) => ({ code, name: String(c['_meta.name'] ?? code) }));
}

/** "es-AR", "es_MX.UTF-8", "ES" → "es"; unknown → "". */
export function match(tag: string | null | undefined): string {
  if (!tag) return '';
  const code = tag.toLowerCase().split(/[-_.@]/)[0];
  return code in catalogs ? code : '';
}

function initial(): string {
  try {
    const saved = match(globalThis.localStorage?.getItem(STORAGE_KEY));
    if (saved) return saved;
  } catch { /* storage disabled */ }
  const nav = globalThis.navigator;
  for (const tag of nav?.languages ?? [nav?.language]) {
    const code = match(tag);
    if (code) return code;
  }
  return 'en';
}

export const locale = writable(initial());

locale.subscribe((code) => {
  if (typeof document !== 'undefined') document.documentElement.lang = code;
});

export function setLocale(code: string) {
  const c = match(code) || 'en';
  try { globalThis.localStorage?.setItem(STORAGE_KEY, c); } catch { /* ignore */ }
  locale.set(c);
}

function lookup(code: string, key: string): Entry | undefined {
  return catalogs[code]?.[key] ?? catalogs.en[key];
}

export function format(code: string, key: string, vars: Vars = {}): string {
  const entry = lookup(code, key);
  if (entry === undefined) return key;
  const text = typeof entry === 'string' ? entry : Number(vars.n) === 1 ? entry.one : entry.other;
  return text.replace(/\{(\w+)\}/g, (m, name) => (name in vars ? String(vars[name]) : m));
}

/** Reactive translator: `$t('key', vars)`. */
export const t = derived(locale, (code) => (key: string, vars?: Vars) => format(code, key, vars));

/** Non-reactive translation for plain TS code. */
export function translate(key: string, vars?: Vars): string {
  return format(get(locale), key, vars);
}

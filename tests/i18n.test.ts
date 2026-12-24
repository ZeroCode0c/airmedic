import { describe, it, expect, beforeEach, afterEach } from 'vitest';
import { readFileSync, readdirSync, mkdtempSync, rmSync, statSync } from 'fs';
import { join } from 'path';
import { tmpdir } from 'os';
import { PassThrough } from 'stream';
import {
  t, setLanguage, match, resolve, saveLanguage, resetLanguage, firstRunPrompt, pickLanguage, configFile,
  CATALOG_DIR, available,
} from '../src/i18n/index.js';

type Cat = Record<string, string | { one: string; other: string }>;
const load = (c: string) => JSON.parse(readFileSync(join(CATALOG_DIR, `${c}.json`), 'utf-8')) as Cat;
const vars = (v: Cat[string]) =>
  (typeof v === 'string' ? [v] : [v.one, v.other]).map(s => [...s.matchAll(/\{(\w+)\}/g)].map(m => m[1]).sort().join(','));

describe('CLI catalogs', () => {
  const en = load('en');
  for (const code of available().filter(c => c !== 'en')) {
    it(`${code} has exactly the English keys, none empty, same variables`, () => {
      const cat = load(code);
      expect(Object.keys(cat).sort()).toEqual(Object.keys(en).sort());
      for (const [k, v] of Object.entries(cat)) {
        expect(typeof v === 'string' ? v.trim() : v.one.trim() && v.other.trim(), k).toBeTruthy();
        expect(new Set(vars(v)), k).toEqual(new Set(vars(en[k])));
      }
    });
  }

  it('every literal key used in src/ exists in en.json', () => {
    const files: string[] = [];
    const walk = (d: string) => {
      for (const f of readdirSync(d)) {
        const p = join(d, f);
        if (statSync(p).isDirectory()) walk(p);
        else if (p.endsWith('.ts')) files.push(p);
      }
    };
    walk(join(CATALOG_DIR, '..', 'src'));
    const missing: string[] = [];
    for (const f of files) {
      const src = readFileSync(f, 'utf-8');
      for (const m of src.matchAll(/\bt\(\s*'([^'`$]+)'/g)) if (!(m[1] in en)) missing.push(`${f}: ${m[1]}`);
      // Error messages thrown as catalog keys.
      for (const m of src.matchAll(/new Error\('([a-z_]+(?:\.[a-z_]+)+)'\)/g)) {
        if (m[1].startsWith('alerts.')) continue; // API error codes, not shown by the CLI
        if (!(m[1] in en)) missing.push(`${f}: ${m[1]}`);
      }
    }
    expect(missing).toEqual([]);
  });

  it('dynamic key families are complete', () => {
    for (const q of ['excellent', 'good', 'fair', 'weak', 'very_weak', 'unknown']) expect(en[`signal.q.${q}`]).toBeTruthy();
    for (const p of ['latency', 'download', 'upload']) expect(en[`speed.${p}`]).toBeTruthy();
    for (const o of ['env', 'config', 'system', 'default']) expect(en[`lang.origin.${o}`]).toBeTruthy();
    for (const l of ['low', 'medium', 'high']) expect(en[`doctor.cong.${l}`]).toBeTruthy();
    for (const w of ['weak_signal', 'signal_unknown', 'slow_gateway', 'ping_failed', 'high_latency', 'slow_download',
      'speed_failed', 'congested', 'band_24', 'no_dns', 'no_gateway']) expect(en[`doctor.w.${w}`]).toBeTruthy();
  });
});

describe('t()', () => {
  afterEach(() => setLanguage('en'));
  it('defaults to English, replaces variables, picks plurals', () => {
    expect(t('list.count', { n: 1 })).toBe('1 network');
    expect(t('list.count', { n: 3 })).toBe('3 networks');
    setLanguage('es');
    expect(t('list.count', { n: 1 })).toBe('1 red');
    expect(t('dns.setting', { servers: '1.1.1.1' })).toBe('Cambiando el DNS a 1.1.1.1…');
  });
  it('leaves unknown placeholders and returns the key when missing', () => {
    expect(t('dns.setting')).toContain('{servers}');
    expect(t('no.such.key')).toBe('no.such.key');
  });
});

describe('language resolution', () => {
  let dir: string;
  const saved = { ...process.env };
  beforeEach(() => {
    dir = mkdtempSync(join(tmpdir(), 'airmedic-i18n-'));
    process.env.XDG_CONFIG_HOME = dir;
    for (const k of ['AIRMEDIC_LANG', 'LC_ALL', 'LC_MESSAGES', 'LANG']) delete process.env[k];
  });
  afterEach(() => {
    process.env = { ...saved };
    rmSync(dir, { recursive: true, force: true });
    setLanguage('en');
  });

  it('match() normalises locale tags', () => {
    expect(match('es_AR.UTF-8')).toBe('es');
    expect(match('es-MX')).toBe('es');
    expect(match('ES')).toBe('es');
    expect(match('C')).toBe('');
    expect(match('POSIX')).toBe('');
    expect(match('xx_YY')).toBe('');
  });

  it('priority: env > config > system > default', () => {
    expect(resolve()).toEqual({ code: 'en', origin: 'default' });
    process.env.LANG = 'es_ES.UTF-8';
    expect(resolve()).toEqual({ code: 'es', origin: 'system' });
    saveLanguage('en');
    expect(resolve()).toEqual({ code: 'en', origin: 'config' });
    process.env.AIRMEDIC_LANG = 'es';
    expect(resolve()).toEqual({ code: 'es', origin: 'env' });
    resetLanguage();
    delete process.env.AIRMEDIC_LANG;
    expect(resolve().origin).toBe('system');
  });

  it('uses the first non-empty of LC_ALL, LC_MESSAGES, LANG', () => {
    process.env.LC_ALL = '';
    process.env.LC_MESSAGES = 'es_ES';
    process.env.LANG = 'en_US';
    expect(resolve().code).toBe('es');
  });

  // Windows has no POSIX permission bits.
  it.skipIf(process.platform === 'win32')('config file is private', () => {
    saveLanguage('es');
    expect(statSync(configFile()).mode & 0o777).toBe(0o600);
  });

  it('pickLanguage accepts number, code, name or Enter', () => {
    const langs = ['en', 'es'];
    expect(pickLanguage('2', langs, 'en')).toBe('es');
    expect(pickLanguage('es', langs, 'en')).toBe('es');
    expect(pickLanguage('Español', langs, 'en')).toBe('es');
    expect(pickLanguage('', langs, 'es')).toBe('es');
    expect(pickLanguage('9', langs, 'en')).toBe('');
  });

  it('first-run prompt saves the choice', async () => {
    const input = new PassThrough();
    const output = new PassThrough();
    let text = '';
    output.on('data', d => { text += d; });
    const p = firstRunPrompt(input, output, true);
    input.end('2\n');
    await p;
    expect(resolve()).toEqual({ code: 'es', origin: 'config' });
    expect(text).toContain('Español');
  });

  it('three invalid answers use the suggestion without saving', async () => {
    process.env.LANG = 'es_ES.UTF-8';
    const input = new PassThrough();
    const output = new PassThrough();
    output.resume();
    const p = firstRunPrompt(input, output, true);
    input.end('x\ny\nz\n');
    await p;
    expect(resolve().origin).toBe('system');
    expect(t('signal.signal')).toBe('Señal');
  });

  it('never asks without a TTY', async () => {
    const input = new PassThrough();
    const output = new PassThrough();
    let wrote = false;
    output.on('data', () => { wrote = true; });
    await firstRunPrompt(input, output, false);
    expect(wrote).toBe(false);
  });
});

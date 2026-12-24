import { describe, it, expect } from 'vitest';
import { readFileSync, readdirSync, statSync } from 'fs';
import { join, dirname } from 'path';
import { fileURLToPath } from 'url';
import { wifiQrPayload, escapeWifiValue } from '../web/src/lib/utils/wifiqr.js';
import { averageLatency, transferredBytes, formatUptime } from '../web/src/lib/utils/format.js';

const root = join(dirname(fileURLToPath(import.meta.url)), '..', 'web', 'src');
const i18nDir = join(root, 'lib', 'i18n');

type Entry = string | { one: string; other: string };
const load = (code: string): Record<string, Entry> =>
  JSON.parse(readFileSync(join(i18nDir, `${code}.json`), 'utf-8'));

const codes = readdirSync(i18nDir).filter(f => f.endsWith('.json')).map(f => f.replace(/\.json$/, ''));
const en = load('en');

function forms(e: Entry): string[] {
  return typeof e === 'string' ? [e] : [e.one, e.other];
}

function vars(e: Entry): string[] {
  return [...new Set(forms(e).flatMap(f => [...f.matchAll(/\{(\w+)\}/g)].map(m => m[1])))].sort();
}

function walk(dir: string): string[] {
  return readdirSync(dir).flatMap(name => {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) return walk(p);
    return /\.(svelte|ts)$/.test(name) ? [p] : [];
  });
}

describe('dashboard i18n catalogs', () => {
  it('ships English and Spanish', () => {
    expect(codes).toEqual(expect.arrayContaining(['en', 'es']));
  });

  for (const code of codes) {
    describe(code, () => {
      const cat = load(code);

      it('has exactly the English keys', () => {
        expect(Object.keys(cat).sort()).toEqual(Object.keys(en).sort());
      });

      it('has no empty values and well-formed plurals', () => {
        for (const [key, value] of Object.entries(cat)) {
          if (typeof value !== 'string') {
            expect(Object.keys(value).sort(), key).toEqual(['one', 'other']);
          }
          for (const f of forms(value)) expect(f.trim(), key).not.toBe('');
        }
      });

      it('uses the same {variables} as English', () => {
        for (const key of Object.keys(en)) {
          if (cat[key] === undefined) continue;
          expect(vars(cat[key]), key).toEqual(vars(en[key]));
        }
      });
    });
  }

  it('every literal key used in web/src exists in en.json', () => {
    const missing: string[] = [];
    for (const file of walk(root)) {
      const src = readFileSync(file, 'utf-8');
      for (const m of src.matchAll(/(?:\$t|\btranslate|\bt)\(\s*['"`]([a-z0-9_.]+)['"`]/g)) {
        const key = m[1];
        // Dynamic keys (`nav.${page}`) end in '.' or '_' and are checked below.
        if (key.endsWith('.') || key.endsWith('_') || !key.includes('.')) continue;
        if (!(key in en)) missing.push(`${file.slice(root.length + 1)}: ${key}`);
      }
    }
    expect(missing).toEqual([]);
  });

  it('dynamic key families are complete', () => {
    for (const page of ['dashboard', 'history', 'networks', 'dns', 'devices', 'alerts']) {
      expect(en, page).toHaveProperty([`nav.${page}`]);
    }
    for (const m of ['latency', 'download', 'upload']) {
      expect(en).toHaveProperty([`alerts.metric.${m}`]);
      expect(en).toHaveProperty([`alerts.metric_name.${m}`]);
    }
  });
});

describe('dashboard Wi-Fi QR payload', () => {
  it('escapes special characters', () => {
    expect(escapeWifiValue('a;b,c:d"e\\f')).toBe('a\\;b\\,c\\:d\\"e\\\\f');
    expect(wifiQrPayload('My;Net', 'p:w', 'WPA2')).toBe('WIFI:T:WPA;S:My\\;Net;P:p\\:w;;');
  });

  it('uses nopass without a password and WEP when reported', () => {
    expect(wifiQrPayload('Cafe', '')).toBe('WIFI:T:nopass;S:Cafe;;');
    expect(wifiQrPayload('Old', 'abc', 'WEP')).toBe('WIFI:T:WEP;S:Old;P:abc;;');
  });
});

describe('dashboard history stats', () => {
  it('averageLatency ignores timeouts and is null when all timed out', () => {
    expect(averageLatency([{ timestamp: 1, ms: -1 }, { timestamp: 2, ms: -1 }])).toBeNull();
    expect(averageLatency([{ timestamp: 1, ms: 10 }, { timestamp: 2, ms: -1 }, { timestamp: 3, ms: 30 }])).toBe(20);
  });

  it('transferredBytes uses real sample spacing and skips gaps', () => {
    const p = (s: number, mbps: number) => ({ timestamp: s * 1000, downloadMbps: mbps, uploadMbps: 0 });
    // 8 Mbps for 2 intervals of 5 s = 80 Mbit = 10 MB.
    expect(transferredBytes([p(0, 8), p(5, 8), p(10, 8)])).toBe(10_000_000);
    // A 1-hour gap (monitor stopped) is not counted.
    expect(transferredBytes([p(0, 8), p(5, 8), p(10, 8), p(3610, 8), p(3615, 8)])).toBe(15_000_000);
    expect(transferredBytes([p(0, 8)])).toBe(0);
  });

  it('formatUptime counts days', () => {
    expect(formatUptime(0, 61_000)).toBe('00:01:01');
    expect(formatUptime(0, 90_061_000)).toBe('1d 01:01:01');
  });
});

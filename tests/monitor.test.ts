import { describe, it, expect, beforeEach, afterEach } from 'vitest';
import { mkdtempSync, rmSync, statSync, readFileSync, writeFileSync } from 'fs';
import { join } from 'path';
import { tmpdir } from 'os';
import { NetworkMonitor, trimPoints, HISTORY_MS } from '../src/utils/monitor.js';
import { saveHistory, loadHistory, validateRule, loadAlerts, saveAlerts, defaultAlerts } from '../src/utils/store.js';
import { checkAlerts, evaluateRule } from '../src/utils/alerts.js';
import { parsePositiveInt } from '../src/commands/monitor.js';
import { parseIpNeigh, parseArpUnix, parseArpWindows, guessVendor } from '../src/utils/scanner.js';
import { mbps, median } from '../src/utils/speedtest.js';

function fakeMonitor(seq: { rx: number; tx: number }[], ping = async () => 12) {
  let i = 0;
  let now = 1_000_000;
  const m = new NetworkMonitor(5, 'x', {
    getBytes: async () => seq[Math.min(i++, seq.length - 1)],
    ping,
    now: () => (now += 1000),
  });
  return m;
}

describe('NetworkMonitor', () => {
  it('computes Mbps from counter deltas', async () => {
    const m = fakeMonitor([{ rx: 0, tx: 0 }, { rx: 1_250_000, tx: 125_000 }]);
    await m.start();
    m.stop();
    await m.sample();
    expect(m.store.bandwidth[0]).toMatchObject({ downloadMbps: 10, uploadMbps: 1 });
    expect(m.store.totalRx).toBe(1_250_000);
  });

  it('a counter reset counts zero, not a negative or huge spike', async () => {
    const m = fakeMonitor([{ rx: 5_000_000, tx: 5_000_000 }, { rx: 100, tx: 100 }]);
    await m.start();
    m.stop();
    await m.sample();
    expect(m.store.bandwidth[0]).toMatchObject({ downloadMbps: 0, uploadMbps: 0 });
  });

  it('skips overlapping samples while a slow ping is pending', async () => {
    let release!: () => void;
    const m = fakeMonitor([{ rx: 0, tx: 0 }], () => new Promise<number>(r => { release = () => r(5); }));
    await m.start();
    m.stop();
    const a = m.sample();
    await m.sample(); // returns immediately
    release();
    await a;
    expect(m.store.bandwidth).toHaveLength(1);
  });

  it('regression: rejects a non-numeric interval (was a 1 ms busy loop)', () => {
    expect(() => new NetworkMonitor(NaN)).toThrow(RangeError);
    expect(() => new NetworkMonitor(0)).toThrow(RangeError);
    expect(() => parsePositiveInt('abc', 5, 1, 3600)).toThrow(RangeError);
    expect(() => parsePositiveInt('2.5', 5, 1, 3600)).toThrow(RangeError);
    expect(parsePositiveInt(undefined, 5, 1, 3600)).toBe(5);
    expect(parsePositiveInt('10', 5, 1, 3600)).toBe(10);
  });

  it('keeps 7 days of points, not just 24 h', () => {
    const now = Date.now();
    const pts = [now - HISTORY_MS - 1, now - 3 * 86_400_000, now].map(timestamp => ({ timestamp }));
    expect(trimPoints(pts, now)).toHaveLength(2);
  });
});

describe('store', () => {
  let dir: string;
  beforeEach(() => {
    dir = mkdtempSync(join(tmpdir(), 'airmedic-store-'));
    process.env.AIRMEDIC_HOME = dir;
  });
  afterEach(() => {
    delete process.env.AIRMEDIC_HOME;
    rmSync(dir, { recursive: true, force: true });
  });

  it('writes private files atomically and reads them back', async () => {
    const now = Date.now();
    await saveHistory({ bandwidth: [{ timestamp: now, downloadMbps: 1, uploadMbps: 2 }], latency: [{ timestamp: now, ms: 3 }], totalRx: 5, totalTx: 6 });
    if (process.platform !== 'win32') expect(statSync(join(dir, 'history.json')).mode & 0o777).toBe(0o600);
    const h = await loadHistory();
    expect(h.bandwidth).toHaveLength(1);
    expect(h.totalTx).toBe(6);
  });

  it('survives a corrupt or hand-edited history file', async () => {
    writeFileSync(join(dir, 'history.json'), '{"bandwidth": "oops", "latency": [{"timestamp": "x"}]}');
    expect(await loadHistory()).toEqual({ bandwidth: [], latency: [], totalRx: 0, totalTx: 0 });
    writeFileSync(join(dir, 'history.json'), '{trunc');
    expect((await loadHistory()).bandwidth).toEqual([]);
  });

  it('drops invalid alert rules on load and never stores lastTriggered', async () => {
    const cfg = defaultAlerts();
    cfg.rules[0].lastTriggered = 123;
    await saveAlerts(cfg);
    expect(readFileSync(join(dir, 'alerts.json'), 'utf-8')).not.toContain('lastTriggered');
    writeFileSync(join(dir, 'alerts.json'), JSON.stringify({ rules: [{ id: 'a', metric: 'bogus' }, { id: 'b', metric: 'upload', condition: 'below', threshold: 1 }] }));
    const loaded = await loadAlerts();
    expect(loaded.rules.map(r => r.id)).toEqual(['b']);
  });

  it('validateRule', () => {
    expect(validateRule({ metric: 'latency', condition: 'above', threshold: '80' }).threshold).toBe(80);
    expect(() => validateRule({ metric: 'latency', condition: 'sideways', threshold: 1 })).toThrow('alerts.err.condition');
    expect(() => validateRule({ metric: 'latency', condition: 'above', threshold: -1 })).toThrow('alerts.err.threshold');
    expect(() => validateRule({ metric: 'latency', condition: 'above', threshold: 1, webhookUrl: 'javascript:alert(1)' })).toThrow('alerts.err.webhook');
  });
});

describe('alerts', () => {
  const bw = { timestamp: 0, downloadMbps: 3, uploadMbps: 1 };
  it('a latency timeout does not fire "below" or "above" rules', () => {
    expect(evaluateRule({ id: 'x', enabled: true, metric: 'latency', condition: 'below', threshold: 10 }, bw, { timestamp: 0, ms: -1 })).toBeNull();
  });
  it('fires once per cooldown', () => {
    const cfg = { desktopNotifications: false, rules: [{ id: 'd', enabled: true, metric: 'download' as const, condition: 'below' as const, threshold: 5 }] };
    expect(checkAlerts(cfg, bw, { timestamp: 0, ms: 5 }, 1_000_000, false)).toHaveLength(1);
    expect(checkAlerts(cfg, bw, { timestamp: 0, ms: 5 }, 1_000_000 + 60_000, false)).toHaveLength(0);
    expect(checkAlerts(cfg, bw, { timestamp: 0, ms: 5 }, 1_000_000 + 6 * 60_000, false)).toHaveLength(1);
  });
});

describe('scanner parsers', () => {
  it('ip neigh skips FAILED and multicast entries', () => {
    const out = `192.168.1.1 dev wlan0 lladdr b8:27:eb:00:11:22 REACHABLE
192.168.1.9 dev wlan0  FAILED
192.168.1.7 dev wlan0 lladdr 01:00:5e:00:00:fb STALE
192.168.1.5 dev wlan0 lladdr 5a:11:22:33:44:55 STALE`;
    const d = parseIpNeigh(out);
    expect(d.map(x => x.ip)).toEqual(['192.168.1.1', '192.168.1.5']);
    expect(d[0].type).toBe('Raspberry Pi');
    expect(d[1].type).toBe('Private (random MAC)');
  });
  it('arp -a on macOS normalises short MACs', () => {
    const d = parseArpUnix('router.lan (192.168.1.1) at a:b:c:d:e:f on en0 ifscope [ethernet]\n? (192.168.1.255) at ff:ff:ff:ff:ff:ff on en0');
    expect(d).toEqual([{ ip: '192.168.1.1', mac: '0a:0b:0c:0d:0e:0f', hostname: 'router.lan', type: 'Private (random MAC)' }]);
  });
  it('arp -a on Windows', () => {
    const d = parseArpWindows('  192.168.1.1          b8-27-eb-00-11-22     dynamic\r\n  192.168.1.255        ff-ff-ff-ff-ff-ff     static');
    expect(d).toHaveLength(1);
    expect(d[0].mac).toBe('b8:27:eb:00:11:22');
  });
  it('guessVendor', () => {
    expect(guessVendor('00:1a:2b:00:00:00')).toBe('Cisco');
    expect(guessVendor('00:00:00:00:00:01')).toBe('Unknown');
  });
});

describe('speed test math', () => {
  it('mbps and median', () => {
    expect(mbps(1_250_000, 1000)).toBe(10);
    expect(mbps(100, 0)).toBe(0);
    expect(median([5, 1, 3])).toBe(3);
    expect(median([4, 1, 3, 2])).toBe(2.5);
    expect(median([])).toBe(-1);
  });
});

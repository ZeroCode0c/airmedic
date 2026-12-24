import { describe, it, expect, beforeAll, afterAll } from 'vitest';
import { mkdtempSync, writeFileSync, mkdirSync, rmSync } from 'fs';
import { join, resolve } from 'path';
import { tmpdir } from 'os';
import { request } from 'http';
import type { AddressInfo } from 'net';
import { createDashboardServer, resolveStatic, COOKIE } from '../src/server.js';
import { NetworkMonitor } from '../src/utils/monitor.js';
import { defaultAlerts } from '../src/utils/store.js';

const TOKEN = 'a'.repeat(48);
let root: string;
let port: number;
let server: ReturnType<typeof createDashboardServer>;
const calls: string[][] = [];

function req(path: string, opts: { method?: string; headers?: Record<string, string>; body?: string; auth?: boolean } = {}) {
  return new Promise<{ status: number; headers: Record<string, string | string[] | undefined>; body: string }>((ok, fail) => {
    const headers: Record<string, string> = { Host: `127.0.0.1:${port}`, ...opts.headers };
    if (opts.auth !== false) headers.Cookie = `${COOKIE}=${TOKEN}`;
    // Raw path, so '..' is sent as is (like curl --path-as-is).
    const r = request({ host: '127.0.0.1', port, path, method: opts.method ?? 'GET', headers }, res => {
      let body = '';
      res.on('data', d => { body += d; });
      res.on('end', () => ok({ status: res.statusCode!, headers: res.headers, body }));
    });
    r.on('error', fail);
    if (opts.body !== undefined) r.write(opts.body);
    r.end();
  });
}

async function freePort(): Promise<number> {
  const { createServer } = await import('net');
  return new Promise(r => {
    const s = createServer().listen(0, '127.0.0.1', () => {
      const p = (s.address() as AddressInfo).port;
      s.close(() => r(p));
    });
  });
}

beforeAll(async () => {
  root = mkdtempSync(join(tmpdir(), 'airmedic-web-'));
  mkdirSync(join(root, 'dist', 'assets'), { recursive: true });
  writeFileSync(join(root, 'dist', 'index.html'), '<h1>app</h1>');
  writeFileSync(join(root, 'dist', 'assets', 'app.js'), 'console.log(1)');
  writeFileSync(join(root, 'secret.txt'), 'TOP SECRET');
  const monitor = new NetworkMonitor(5, '1.1.1.1', { getBytes: async () => ({ rx: 0, tx: 0 }), ping: async () => 10 });
  monitor.store.bandwidth = Array.from({ length: 1000 }, (_, i) => ({ timestamp: Date.now() - (1000 - i) * 1000, downloadMbps: 1, uploadMbps: 1 }));
  monitor.store.latency = monitor.store.bandwidth.map(p => ({ timestamp: p.timestamp, ms: 10 }));
  port = await freePort();
  server = createDashboardServer({
    monitor, alerts: defaultAlerts(), token: TOKEN, host: '127.0.0.1', port, webDist: join(root, 'dist'),
    deps: {
      listSavedNetworks: async () => [{ name: 'HomeOffice', security: '' }],
      getPassword: async () => 's3cret',
      getNetworkSecurity: async () => 'WPA2',
      getDnsServers: async () => ['1.1.1.1'],
      setDns: async s => { calls.push(['set', ...s]); },
      resetDns: async () => { calls.push(['reset']); },
      describeDns: () => '',
      scanNetwork: async () => [],
      getLocalIP: async () => '192.168.1.20',
      getGateway: async () => '192.168.1.1',
      getAlertLog: () => [],
      saveAlerts: async () => {},
    },
  });
  await new Promise<void>(r => server.listen(port, '127.0.0.1', () => r()));
});

afterAll(() => {
  server?.close();
  rmSync(root, { recursive: true, force: true });
});

describe('resolveStatic', () => {
  it('stays inside the root', () => {
    expect(resolveStatic('/srv/www', '/index.html')).toBe(resolve('/srv/www/index.html'));
    expect(resolveStatic('/srv/www', '/../../etc/passwd')).toBeNull();
    expect(resolveStatic('/srv/www', '/%2e%2e/%2e%2e/etc/passwd')).toBeNull();
    expect(resolveStatic('/srv/www', '/a/../b.js')).toBe(resolve('/srv/www/b.js'));
    expect(resolveStatic('/srv/www', '/a/%00')).toBeNull();
    expect(resolveStatic('/srv/www', '/%E0%A4%A')).toBeNull();
  });
});

describe('dashboard server security', () => {
  it('regression: API needs the token (any site or LAN device could read passwords)', async () => {
    const r = await req('/api/password/HomeOffice', { auth: false });
    expect(r.status).toBe(401);
    expect(r.body).not.toContain('s3cret');
    expect((await req('/events', { auth: false })).status).toBe(401);
    expect((await req('/api/status', { auth: false })).status).toBe(401);
  });

  it('accepts the cookie or a Bearer token', async () => {
    expect(JSON.parse((await req('/api/password/HomeOffice')).body)).toEqual({ password: 's3cret' });
    const r = await req('/api/status', { auth: false, headers: { Authorization: `Bearer ${TOKEN}` } });
    expect(r.status).toBe(200);
  });

  it('never sends CORS headers', async () => {
    const r = await req('/api/networks', { headers: { Origin: 'https://evil.example' } });
    expect(r.headers['access-control-allow-origin']).toBeUndefined();
  });

  it('/auth sets an HttpOnly SameSite=Strict cookie only for the right token', async () => {
    expect((await req('/auth?token=wrong', { auth: false })).status).toBe(401);
    const r = await req(`/auth?token=${TOKEN}`, { auth: false });
    expect(r.status).toBe(302);
    const cookie = String(r.headers['set-cookie']);
    expect(cookie).toContain('HttpOnly');
    expect(cookie).toContain('SameSite=Strict');
  });

  it('rejects foreign Host headers (DNS rebinding)', async () => {
    const r = await req('/api/networks', { headers: { Host: 'evil.example:80' } });
    expect(r.status).toBe(421);
  });

  it('rejects cross-origin writes even with the cookie', async () => {
    const r = await req('/api/dns', {
      method: 'POST', headers: { Origin: 'https://evil.example', 'Content-Type': 'application/json' },
      body: JSON.stringify({ primary: '6.6.6.6' }),
    });
    expect(r.status).toBe(403);
    expect(calls).toEqual([]);
  });

  it('regression: path traversal cannot read files outside web/dist', async () => {
    for (const p of ['/../secret.txt', '/%2e%2e/secret.txt', '/assets/../../secret.txt']) {
      const r = await req(p);
      expect(r.body, p).not.toContain('TOP SECRET');
    }
  });

  it('serves assets, SPA fallback for routes, 404 for missing assets', async () => {
    expect((await req('/assets/app.js')).body).toBe('console.log(1)');
    expect((await req('/history')).body).toContain('app');
    expect((await req('/assets/missing.js')).status).toBe(404);
  });

  it('regression: malformed JSON answers 400 instead of crashing the server', async () => {
    const r = await req('/api/dns', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{nope' });
    expect(r.status).toBe(400);
    expect((await req('/api/status')).status).toBe(200);
  });

  it('validates DNS input and supports reset', async () => {
    const post = (body: unknown) => req('/api/dns', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    expect((await post({ primary: '1.1.1.1; rm -rf /' })).status).toBe(400);
    expect((await post({ primary: '9.9.9.9', secondary: '2620:fe::fe' })).status).toBe(200);
    expect((await post({ reset: true })).status).toBe(200);
    expect(calls).toEqual([['set', '9.9.9.9', '2620:fe::fe'], ['reset']]);
  });

  it('validates alert rules', async () => {
    const post = (body: unknown) => req('/api/alerts', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    expect((await post({ action: 'add', rule: { metric: 'packetLoss', condition: 'above', threshold: 1 } })).status).toBe(400);
    expect((await post({ action: 'add', rule: { metric: 'latency', condition: 'above', threshold: 'x' } })).status).toBe(400);
    expect((await post({ action: 'add', rule: { metric: 'latency', condition: 'above', threshold: 50, webhookUrl: 'file:///etc/passwd' } })).status).toBe(400);
    expect((await post({ action: 'add', rule: { metric: 'latency', condition: 'above', threshold: 50 } })).status).toBe(200);
    const rules = JSON.parse((await req('/api/alerts')).body).rules;
    expect(rules.some((r: { threshold: number }) => r.threshold === 50)).toBe(true);
  });

  it('regression: SSE sends one capped history event instead of replaying every point', async () => {
    const body = await new Promise<string>((ok, fail) => {
      const r = request({ host: '127.0.0.1', port, path: '/events', headers: { Host: `127.0.0.1:${port}`, Cookie: `${COOKIE}=${TOKEN}` } }, res => {
        let data = '';
        res.on('data', d => {
          data += d;
          if (data.includes('event: info')) { r.destroy(); ok(data); }
        });
      });
      r.on('error', e => (e.message.includes('socket hang up') ? undefined : fail(e)));
      r.end();
    });
    expect(body).not.toContain('event: tick');
    const history = JSON.parse(body.split('event: history\ndata: ')[1].split('\n')[0]);
    expect(history.bandwidth).toHaveLength(720);
  });

  it('sends security headers', async () => {
    const r = await req('/');
    expect(r.headers['x-frame-options']).toBe('DENY');
    expect(r.headers['content-security-policy']).toContain("default-src 'self'");
    expect(r.headers['referrer-policy']).toBe('no-referrer');
  });
});

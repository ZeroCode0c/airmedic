import { createServer, type IncomingMessage, type Server, type ServerResponse } from 'http';
import { timingSafeEqual } from 'crypto';
import { readFile, stat } from 'fs/promises';
import { extname, resolve, sep } from 'path';
import { formatBytes, type NetworkMonitor } from './utils/monitor.js';
import { validateRule, type AlertRule, type AlertsConfig } from './utils/store.js';
import { validateDnsServers } from './utils/dns.js';
import type { SavedNetwork } from './utils/wifi.js';
import type { NetworkDevice } from './utils/scanner.js';
import type { AlertEvent } from './utils/alerts.js';

export const COOKIE = 'airmedic_token';
const MAX_BODY = 64 * 1024;
const SSE_HISTORY_POINTS = 720;

const MIME: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.json': 'application/json',
  '.png': 'image/png',
  '.ico': 'image/x-icon',
  '.woff2': 'font/woff2',
  '.webmanifest': 'application/manifest+json',
};

const SECURITY_HEADERS = {
  'X-Content-Type-Options': 'nosniff',
  'X-Frame-Options': 'DENY',
  'Referrer-Policy': 'no-referrer',
  'Content-Security-Policy':
    "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'",
};

export interface ServerDeps {
  listSavedNetworks(): Promise<SavedNetwork[]>;
  getPassword(name: string): Promise<string>;
  getNetworkSecurity(name: string): Promise<string>;
  getDnsServers(): Promise<string[]>;
  setDns(servers: string[]): Promise<void>;
  resetDns(): Promise<void>;
  describeDns(server: string): string;
  scanNetwork(): Promise<NetworkDevice[]>;
  getLocalIP(): Promise<string>;
  getGateway(): Promise<string>;
  getAlertLog(): AlertEvent[];
  saveAlerts(config: AlertsConfig): Promise<void>;
}

export interface ServerOptions {
  monitor: NetworkMonitor;
  alerts: AlertsConfig;
  token: string;
  /** Address the server binds to; loopback addresses also enable the Host header check. */
  host: string;
  port: number;
  webDist: string;
  deps: ServerDeps;
}

class HttpError extends Error {
  constructor(public status: number, message: string) {
    super(message);
  }
}

export function isLoopback(host: string): boolean {
  return host === 'localhost' || host === '::1' || host.startsWith('127.');
}

function safeEqual(a: string, b: string): boolean {
  const x = Buffer.from(a);
  const y = Buffer.from(b);
  return x.length === y.length && timingSafeEqual(x, y);
}

function parseCookies(header: string | undefined): Record<string, string> {
  const out: Record<string, string> = {};
  for (const part of (header ?? '').split(';')) {
    const i = part.indexOf('=');
    if (i > 0) out[part.slice(0, i).trim()] = part.slice(i + 1).trim();
  }
  return out;
}

/** Resolve a URL path inside `root`, or null if it escapes it. */
export function resolveStatic(root: string, urlPath: string): string | null {
  let decoded: string;
  try {
    decoded = decodeURIComponent(urlPath);
  } catch {
    return null;
  }
  if (decoded.includes('\0')) return null;
  const base = resolve(root);
  const target = resolve(base, '.' + (decoded.startsWith('/') ? decoded : '/' + decoded));
  if (target !== base && !target.startsWith(base + sep)) return null;
  return target;
}

export function createDashboardServer(opts: ServerOptions): Server {
  const { monitor, deps, token } = opts;
  const clients = new Set<ServerResponse>();
  const allowedHosts = new Set(
    ['127.0.0.1', 'localhost', '[::1]', opts.host].map(h => `${h}:${opts.port}`),
  );

  function authorized(req: IncomingMessage): boolean {
    const cookie = parseCookies(req.headers.cookie)[COOKIE];
    if (cookie && safeEqual(cookie, token)) return true;
    const auth = req.headers.authorization;
    return !!auth && auth.startsWith('Bearer ') && safeEqual(auth.slice(7).trim(), token);
  }

  function send(res: ServerResponse, status: number, body: string | Buffer, type: string, extra: Record<string, string> = {}) {
    res.writeHead(status, { ...SECURITY_HEADERS, 'Content-Type': type, 'Cache-Control': 'no-store', ...extra });
    res.end(body);
  }

  function json(res: ServerResponse, data: unknown, status = 200) {
    send(res, status, JSON.stringify(data), 'application/json; charset=utf-8');
  }

  async function readJson(req: IncomingMessage): Promise<Record<string, unknown>> {
    const type = req.headers['content-type'] ?? '';
    if (!type.toLowerCase().startsWith('application/json')) throw new HttpError(415, 'expected application/json');
    const chunks: Buffer[] = [];
    let size = 0;
    for await (const chunk of req) {
      size += (chunk as Buffer).length;
      if (size > MAX_BODY) throw new HttpError(413, 'body too large');
      chunks.push(chunk as Buffer);
    }
    try {
      const value = JSON.parse(Buffer.concat(chunks).toString('utf-8')) as unknown;
      if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error();
      return value as Record<string, unknown>;
    } catch {
      throw new HttpError(400, 'invalid JSON body');
    }
  }

  async function info() {
    const [localIP, gateway, dns] = await Promise.all([deps.getLocalIP(), deps.getGateway(), deps.getDnsServers()]);
    return {
      localIP,
      gateway,
      dns: dns.map(s => ({ address: s, provider: deps.describeDns(s) })),
      startedAt: monitor.store.startedAt,
    };
  }

  function sse(res: ServerResponse, event: string, data: unknown) {
    res.write(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`);
  }

  monitor.onData((store, { bw, lat }) => {
    const payload = { bw, lat, totalRx: formatBytes(store.totalRx), totalTx: formatBytes(store.totalTx) };
    for (const c of clients) sse(c, 'tick', payload);
  });

  const heartbeat = setInterval(() => {
    for (const c of clients) c.write(': keep-alive\n\n');
  }, 25_000);
  const infoTimer = setInterval(() => {
    if (clients.size === 0) return;
    info().then(i => { for (const c of clients) sse(c, 'info', i); }).catch(() => {});
  }, 60_000);

  async function api(req: IncomingMessage, res: ServerResponse, path: string, query: URLSearchParams) {
    const method = req.method ?? 'GET';

    if (path === '/events') {
      res.writeHead(200, {
        ...SECURITY_HEADERS,
        'Content-Type': 'text/event-stream; charset=utf-8',
        'Cache-Control': 'no-store',
        Connection: 'keep-alive',
        'X-Accel-Buffering': 'no',
      });
      clients.add(res);
      req.on('close', () => clients.delete(res));
      sse(res, 'history', {
        bandwidth: monitor.store.bandwidth.slice(-SSE_HISTORY_POINTS),
        latency: monitor.store.latency.slice(-SSE_HISTORY_POINTS),
        totalRx: formatBytes(monitor.store.totalRx),
        totalTx: formatBytes(monitor.store.totalTx),
      });
      sse(res, 'alert', { log: deps.getAlertLog() });
      sse(res, 'info', await info());
      return;
    }

    if (path === '/api/networks' && method === 'GET') {
      const networks = await deps.listSavedNetworks();
      const withSecurity = await Promise.all(
        networks.map(async n => ({ name: n.name, security: n.security || await deps.getNetworkSecurity(n.name).catch(() => '') })),
      );
      return json(res, withSecurity);
    }

    if (path.startsWith('/api/password/') && method === 'GET') {
      let name: string;
      try {
        name = decodeURIComponent(path.slice('/api/password/'.length));
      } catch {
        throw new HttpError(400, 'bad network name');
      }
      if (!name) throw new HttpError(400, 'bad network name');
      const password = await deps.getPassword(name).catch(() => '');
      return json(res, { password });
    }

    if (path === '/api/dns' && method === 'GET') {
      const servers = await deps.getDnsServers();
      return json(res, { servers: servers.map(s => ({ address: s, provider: deps.describeDns(s) })) });
    }
    if (path === '/api/dns' && method === 'POST') {
      const body = await readJson(req);
      try {
        if (body.reset === true) await deps.resetDns();
        else await deps.setDns(validateDnsServers(body.primary, body.secondary));
        return json(res, { ok: true });
      } catch (e) {
        const msg = e instanceof Error ? e.message : 'failed';
        return json(res, { ok: false, error: msg }, msg.startsWith('dns.err.') ? 400 : 500);
      }
    }

    if (path === '/api/devices' && method === 'GET') {
      return json(res, await deps.scanNetwork());
    }

    if (path === '/api/alerts' && method === 'GET') {
      return json(res, { ...opts.alerts, rules: opts.alerts.rules.map(({ lastTriggered: _l, ...r }) => r) });
    }
    if (path === '/api/alerts' && method === 'POST') {
      const body = await readJson(req);
      const cfg = opts.alerts;
      if (body.action === 'add') {
        let rule: AlertRule;
        try {
          rule = { ...validateRule(body.rule), id: `rule-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`, enabled: true };
        } catch (e) {
          return json(res, { ok: false, error: (e as Error).message }, 400);
        }
        cfg.rules.push(rule);
      } else if (body.action === 'toggle') {
        const rule = cfg.rules.find(r => r.id === body.id);
        if (!rule) return json(res, { ok: false, error: 'alerts.err.not_found' }, 404);
        rule.enabled = body.enabled === true;
      } else if (body.action === 'delete') {
        cfg.rules = cfg.rules.filter(r => r.id !== body.id);
      } else if (body.action === 'notifications') {
        cfg.desktopNotifications = body.enabled === true;
      } else {
        return json(res, { ok: false, error: 'alerts.err.action' }, 400);
      }
      await deps.saveAlerts(cfg);
      return json(res, { ok: true });
    }

    if (path === '/api/alerts/log' && method === 'GET') {
      return json(res, deps.getAlertLog());
    }

    if (path === '/api/history' && method === 'GET') {
      const ranges: Record<string, number> = { '1h': 3_600_000, '6h': 21_600_000, '24h': 86_400_000, '7d': 604_800_000 };
      const range = query.get('range') ?? '24h';
      const cutoff = Date.now() - (ranges[range] ?? ranges['24h']);
      return json(res, {
        bandwidth: monitor.store.bandwidth.filter(p => p.timestamp > cutoff),
        latency: monitor.store.latency.filter(p => p.timestamp > cutoff),
        totalTransfer: formatBytes(monitor.store.totalRx + monitor.store.totalTx),
      });
    }

    if (path === '/api/status' && method === 'GET') {
      const last = monitor.store.bandwidth.at(-1);
      const lastLat = monitor.store.latency.at(-1);
      return json(res, {
        downloadMbps: last?.downloadMbps ?? 0,
        uploadMbps: last?.uploadMbps ?? 0,
        latencyMs: lastLat?.ms ?? -1,
        totalRxBytes: monitor.store.totalRx,
        totalTxBytes: monitor.store.totalTx,
        uptime: Date.now() - monitor.store.startedAt,
      });
    }

    throw new HttpError(path.startsWith('/api/') ? 404 : 405, 'not found');
  }

  async function serveStatic(res: ServerResponse, path: string) {
    let file = resolveStatic(opts.webDist, path === '/' ? '/index.html' : path);
    if (!file) throw new HttpError(404, 'not found');
    const isFile = await stat(file).then(s => s.isFile()).catch(() => false);
    if (!isFile) {
      // SPA fallback for routes, real 404 for missing assets.
      if (extname(path)) throw new HttpError(404, 'not found');
      file = resolve(opts.webDist, 'index.html');
    }
    let data: Buffer;
    try {
      data = await readFile(file);
    } catch {
      return send(res, 503, '<h1>Dashboard not built</h1><p>Run <code>npm run build:web</code> first.</p>', 'text/html; charset=utf-8');
    }
    const immutable = file.includes(`${sep}assets${sep}`);
    send(res, 200, data, MIME[extname(file)] ?? 'application/octet-stream', {
      'Cache-Control': immutable ? 'public, max-age=31536000, immutable' : 'no-cache',
    });
  }

  const server = createServer((req, res) => {
    void (async () => {
      const url = new URL(req.url ?? '/', 'http://local');
      const path = url.pathname;
      const method = req.method ?? 'GET';

      // DNS-rebinding guard: on loopback, only answer to our own host names.
      if (isLoopback(opts.host) && !allowedHosts.has(req.headers.host ?? '')) {
        throw new HttpError(421, 'unexpected Host header');
      }
      // Cross-site requests never get through, even with a cookie.
      const origin = req.headers.origin;
      if (origin && method !== 'GET' && method !== 'HEAD') {
        let originHost = '';
        try { originHost = new URL(origin).host; } catch { /* invalid */ }
        if (originHost !== req.headers.host) throw new HttpError(403, 'cross-origin request');
      }

      if (path === '/auth') {
        const given = url.searchParams.get('token') ?? '';
        if (!given || !safeEqual(given, token)) {
          return send(res, 401, '<h1>Invalid or expired link</h1><p>Open the link printed by <code>airmedic monitor</code>.</p>', 'text/html; charset=utf-8');
        }
        return send(res, 302, '', 'text/plain', {
          'Set-Cookie': `${COOKIE}=${token}; HttpOnly; SameSite=Strict; Path=/`,
          Location: '/',
        });
      }

      if (path === '/events' || path.startsWith('/api/')) {
        if (!authorized(req)) return json(res, { ok: false, error: 'unauthorized' }, 401);
        return api(req, res, path, url.searchParams);
      }

      if (method !== 'GET' && method !== 'HEAD') throw new HttpError(405, 'method not allowed');
      return serveStatic(res, path);
    })().catch((err: unknown) => {
      if (res.headersSent) {
        res.end();
        return;
      }
      const status = err instanceof HttpError ? err.status : 500;
      const message = err instanceof HttpError ? err.message : 'internal error';
      json(res, { ok: false, error: message }, status);
    });
  });

  server.on('close', () => {
    clearInterval(heartbeat);
    clearInterval(infoTimer);
    for (const c of clients) c.end();
    clients.clear();
  });

  return server;
}

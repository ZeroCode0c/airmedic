import { platform } from 'os';
import { readFile } from 'fs/promises';
import { run } from './exec.js';
import { parseProcNetDev, isVirtualInterface } from './parse.js';
import { getDefaultInterface, pingOnce } from './network.js';

const os = platform();

export interface BandwidthPoint {
  timestamp: number;
  downloadMbps: number;
  uploadMbps: number;
}

export interface LatencyPoint {
  timestamp: number;
  ms: number;
}

export interface MonitorStore {
  bandwidth: BandwidthPoint[];
  latency: LatencyPoint[];
  totalRx: number;
  totalTx: number;
  startedAt: number;
}

export const HISTORY_MS = 7 * 24 * 60 * 60 * 1000;
const HARD_CAP = 150_000;

// ── Raw byte counters ──────────────────────────────────────────────

/**
 * Bytes on the interface that carries the default route. Summing every
 * interface counts the same traffic twice (docker bridges, veth pairs, VPN
 * tunnels on top of Wi-Fi).
 */
async function linuxGetBytes(): Promise<{ rx: number; tx: number }> {
  const counters = parseProcNetDev(await readFile('/proc/net/dev', 'utf-8'));
  const iface = await getDefaultInterface();
  if (iface && counters[iface] && !isVirtualInterface(iface)) return counters[iface];
  let rx = 0, tx = 0;
  for (const [name, c] of Object.entries(counters)) {
    if (isVirtualInterface(name)) continue;
    rx += c.rx;
    tx += c.tx;
  }
  return { rx, tx };
}

async function winGetBytes(): Promise<{ rx: number; tx: number }> {
  const out = await run('netstat', ['-e']);
  for (const line of out.split(/\r?\n/)) {
    // "Bytes  123  456" — the label is localized but always the first word.
    const m = line.trim().match(/^\S+\s+(\d+)\s+(\d+)\s*$/);
    if (m) return { rx: parseInt(m[1], 10) || 0, tx: parseInt(m[2], 10) || 0 };
  }
  return { rx: 0, tx: 0 };
}

async function macGetBytes(): Promise<{ rx: number; tx: number }> {
  const iface = (await getDefaultInterface()) || 'en0';
  const out = await run('netstat', ['-ibn', '-I', iface]);
  for (const line of out.split('\n')) {
    const parts = line.trim().split(/\s+/);
    // Name Mtu Network Address Ipkts Ierrs Ibytes Opkts Oerrs Obytes Coll
    if (parts[0] === iface && parts[2]?.startsWith('<Link')) {
      return { rx: parseInt(parts[6], 10) || 0, tx: parseInt(parts[9], 10) || 0 };
    }
  }
  return { rx: 0, tx: 0 };
}

export async function getNetBytes(): Promise<{ rx: number; tx: number }> {
  try {
    if (os === 'linux') return await linuxGetBytes();
    if (os === 'darwin') return await macGetBytes();
    return await winGetBytes();
  } catch {
    return { rx: 0, tx: 0 };
  }
}

/** Drop points older than the retention window and cap the array length. */
export function trimPoints<T extends { timestamp: number }>(points: T[], now = Date.now()): T[] {
  const cutoff = now - HISTORY_MS;
  let start = 0;
  while (start < points.length && points[start].timestamp <= cutoff) start++;
  const kept = start ? points.slice(start) : points;
  return kept.length > HARD_CAP ? kept.slice(-HARD_CAP) : kept;
}

// ── Monitor ────────────────────────────────────────────────────────

type Listener = (store: MonitorStore, latest: { bw: BandwidthPoint; lat: LatencyPoint }) => void;

export interface MonitorDeps {
  getBytes: () => Promise<{ rx: number; tx: number }>;
  ping: (host: string) => Promise<number>;
  now: () => number;
}

export class NetworkMonitor {
  store: MonitorStore;
  private timer: ReturnType<typeof setInterval> | null = null;
  private last: { timestamp: number; rx: number; tx: number } | null = null;
  private sampling = false;
  private listeners = new Set<Listener>();
  private deps: MonitorDeps;

  constructor(
    private sampleSeconds = 5,
    private pingHost = '1.1.1.1',
    deps: Partial<MonitorDeps> = {},
  ) {
    if (!Number.isFinite(sampleSeconds) || sampleSeconds < 1) {
      throw new RangeError('interval must be a number of seconds >= 1');
    }
    this.deps = { getBytes: getNetBytes, ping: pingOnce, now: Date.now, ...deps };
    this.store = { bandwidth: [], latency: [], totalRx: 0, totalTx: 0, startedAt: this.deps.now() };
  }

  onData(fn: Listener): () => void {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  }

  async start(): Promise<void> {
    const bytes = await this.deps.getBytes();
    this.last = { timestamp: this.deps.now(), ...bytes };
    this.timer = setInterval(() => void this.sample(), this.sampleSeconds * 1000);
  }

  stop(): void {
    if (this.timer) clearInterval(this.timer);
    this.timer = null;
  }

  /** Take one sample. Overlapping calls are skipped (a slow ping must not pile up). */
  async sample(): Promise<void> {
    if (this.sampling) return;
    this.sampling = true;
    try {
      const [bytes, ms] = await Promise.all([this.deps.getBytes(), this.deps.ping(this.pingHost)]);
      const now = this.deps.now();
      if (this.last) {
        const elapsed = (now - this.last.timestamp) / 1000;
        // A counter that went backwards was reset (interface restarted): count nothing.
        const rxDiff = bytes.rx >= this.last.rx ? bytes.rx - this.last.rx : 0;
        const txDiff = bytes.tx >= this.last.tx ? bytes.tx - this.last.tx : 0;
        if (elapsed > 0) {
          const bw: BandwidthPoint = {
            timestamp: now,
            downloadMbps: Math.round(((rxDiff * 8) / elapsed / 1_000_000) * 100) / 100,
            uploadMbps: Math.round(((txDiff * 8) / elapsed / 1_000_000) * 100) / 100,
          };
          const lat: LatencyPoint = { timestamp: now, ms };
          this.store.bandwidth.push(bw);
          this.store.latency.push(lat);
          this.store.totalRx += rxDiff;
          this.store.totalTx += txDiff;
          if (this.store.bandwidth.length % 500 === 0 || this.store.bandwidth.length > HARD_CAP) {
            this.store.bandwidth = trimPoints(this.store.bandwidth, now);
            this.store.latency = trimPoints(this.store.latency, now);
          }
          for (const fn of this.listeners) {
            try {
              fn(this.store, { bw, lat });
            } catch { /* a broken listener must not stop sampling */ }
          }
        }
      }
      this.last = { timestamp: now, ...bytes };
    } finally {
      this.sampling = false;
    }
  }
}

export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 ** 2) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 ** 3) return `${(bytes / 1024 ** 2).toFixed(1)} MB`;
  return `${(bytes / 1024 ** 3).toFixed(2)} GB`;
}

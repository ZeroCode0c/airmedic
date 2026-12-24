import { readFile, writeFile, mkdir, rename, chmod } from 'fs/promises';
import { homedir } from 'os';
import { join } from 'path';
import { trimPoints, type BandwidthPoint, type LatencyPoint } from './monitor.js';

export function dataDir(): string {
  return process.env.AIRMEDIC_HOME || join(homedir(), '.airmedic');
}

export interface HistoryData {
  bandwidth: BandwidthPoint[];
  latency: LatencyPoint[];
  totalRx: number;
  totalTx: number;
}

export const METRICS = ['latency', 'download', 'upload'] as const;
export type Metric = (typeof METRICS)[number];

export interface AlertRule {
  id: string;
  enabled: boolean;
  metric: Metric;
  condition: 'above' | 'below';
  threshold: number;
  webhookUrl?: string;
  lastTriggered?: number;
}

export interface AlertsConfig {
  rules: AlertRule[];
  desktopNotifications: boolean;
}

/** Write via a temp file + rename so a crash never leaves half a JSON file; 0600 because it is private. */
async function writeJsonAtomic(file: string, data: unknown): Promise<void> {
  const dir = dataDir();
  await mkdir(dir, { recursive: true, mode: 0o700 });
  const tmp = `${file}.${process.pid}.tmp`;
  await writeFile(tmp, JSON.stringify(data), { mode: 0o600 });
  await rename(tmp, file);
  await chmod(file, 0o600).catch(() => {});
}

function isPoint(p: unknown, key: string): boolean {
  const o = p as Record<string, unknown>;
  return !!o && typeof o.timestamp === 'number' && typeof o[key] === 'number';
}

export async function loadHistory(): Promise<HistoryData> {
  const empty: HistoryData = { bandwidth: [], latency: [], totalRx: 0, totalTx: 0 };
  try {
    const data = JSON.parse(await readFile(join(dataDir(), 'history.json'), 'utf-8')) as Partial<HistoryData>;
    return {
      bandwidth: trimPoints((Array.isArray(data.bandwidth) ? data.bandwidth : []).filter(p => isPoint(p, 'downloadMbps'))),
      latency: trimPoints((Array.isArray(data.latency) ? data.latency : []).filter(p => isPoint(p, 'ms'))),
      totalRx: Number(data.totalRx) || 0,
      totalTx: Number(data.totalTx) || 0,
    };
  } catch {
    return empty;
  }
}

export async function saveHistory(data: HistoryData): Promise<void> {
  await writeJsonAtomic(join(dataDir(), 'history.json'), {
    bandwidth: trimPoints(data.bandwidth),
    latency: trimPoints(data.latency),
    totalRx: data.totalRx,
    totalTx: data.totalTx,
  });
}

export function defaultAlerts(): AlertsConfig {
  return {
    rules: [
      { id: 'lat-high', enabled: true, metric: 'latency', condition: 'above', threshold: 100 },
      { id: 'dl-low', enabled: false, metric: 'download', condition: 'below', threshold: 5 },
    ],
    desktopNotifications: true,
  };
}

/** Validate a rule from the API or from disk; throws a message key on bad input. */
export function validateRule(input: unknown): Omit<AlertRule, 'id' | 'enabled'> {
  const r = (input ?? {}) as Record<string, unknown>;
  if (!METRICS.includes(r.metric as Metric)) throw new Error('alerts.err.metric');
  if (r.condition !== 'above' && r.condition !== 'below') throw new Error('alerts.err.condition');
  const threshold = typeof r.threshold === 'string' ? parseFloat(r.threshold) : r.threshold;
  if (typeof threshold !== 'number' || !Number.isFinite(threshold) || threshold < 0) throw new Error('alerts.err.threshold');
  let webhookUrl: string | undefined;
  if (r.webhookUrl !== undefined && r.webhookUrl !== null && r.webhookUrl !== '') {
    if (typeof r.webhookUrl !== 'string') throw new Error('alerts.err.webhook');
    let u: URL;
    try {
      u = new URL(r.webhookUrl);
    } catch {
      throw new Error('alerts.err.webhook');
    }
    if (u.protocol !== 'https:' && u.protocol !== 'http:') throw new Error('alerts.err.webhook');
    webhookUrl = u.toString();
  }
  return { metric: r.metric as Metric, condition: r.condition, threshold, webhookUrl };
}

export async function loadAlerts(): Promise<AlertsConfig> {
  try {
    const raw = JSON.parse(await readFile(join(dataDir(), 'alerts.json'), 'utf-8')) as Partial<AlertsConfig>;
    const rules: AlertRule[] = [];
    for (const r of Array.isArray(raw.rules) ? raw.rules : []) {
      try {
        rules.push({ ...validateRule(r), id: String(r.id), enabled: r.enabled !== false });
      } catch { /* drop invalid rule */ }
    }
    return { rules, desktopNotifications: raw.desktopNotifications !== false };
  } catch {
    return defaultAlerts();
  }
}

export async function saveAlerts(config: AlertsConfig): Promise<void> {
  const rules = config.rules.map(({ lastTriggered: _drop, ...r }) => r);
  await writeJsonAtomic(join(dataDir(), 'alerts.json'), { ...config, rules });
}

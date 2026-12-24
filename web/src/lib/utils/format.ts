import type { BandwidthPoint, LatencyPoint } from '$lib/types';

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 ** 2) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 ** 3) return `${(bytes / 1024 ** 2).toFixed(1)} MB`;
  return `${(bytes / 1024 ** 3).toFixed(2)} GB`;
}

export function formatUptime(startedAt: number, now = Date.now()): string {
  const diff = Math.max(0, Math.floor((now - startedAt) / 1000));
  const d = Math.floor(diff / 86400);
  const h = String(Math.floor((diff % 86400) / 3600)).padStart(2, '0');
  const m = String(Math.floor((diff % 3600) / 60)).padStart(2, '0');
  const s = String(diff % 60).padStart(2, '0');
  return d > 0 ? `${d}d ${h}:${m}:${s}` : `${h}:${m}:${s}`;
}

/** Mean latency over answered probes only; null when every probe timed out. */
export function averageLatency(points: LatencyPoint[]): number | null {
  const ok = points.filter((p) => p.ms >= 0);
  if (ok.length === 0) return null;
  return ok.reduce((s, p) => s + p.ms, 0) / ok.length;
}

/**
 * Bytes transferred (down + up) estimated from rate samples, using the real time
 * between consecutive samples. Gaps longer than 3× the median interval (the
 * monitor was stopped) are not counted.
 */
export function transferredBytes(points: BandwidthPoint[]): number {
  if (points.length < 2) return 0;
  const sorted = [...points].sort((a, b) => a.timestamp - b.timestamp);
  const deltas: number[] = [];
  for (let i = 1; i < sorted.length; i++) deltas.push(sorted[i].timestamp - sorted[i - 1].timestamp);
  const median = [...deltas].sort((a, b) => a - b)[Math.floor(deltas.length / 2)];
  const maxGap = median * 3;
  let bits = 0;
  for (let i = 1; i < sorted.length; i++) {
    const dt = deltas[i - 1];
    if (dt <= 0 || dt > maxGap) continue;
    const p = sorted[i];
    bits += (p.downloadMbps + p.uploadMbps) * 1_000_000 * (dt / 1000);
  }
  return bits / 8;
}

const BASE = 'https://speed.cloudflare.com';
const REQUEST_TIMEOUT_MS = 15_000;

export interface SpeedResult {
  download: number; // Mbps, 0 when the phase failed
  upload: number;   // Mbps, 0 when the phase failed
  latency: number;  // ms (median HTTP round trip), -1 when it failed
}

export type SpeedPhase = 'latency' | 'download' | 'upload';

export function mbps(bytes: number, ms: number): number {
  if (ms <= 0) return 0;
  return Math.round(((bytes * 8) / (ms / 1000) / 1_000_000) * 100) / 100;
}

export function median(values: number[]): number {
  if (values.length === 0) return -1;
  const s = [...values].sort((a, b) => a - b);
  const mid = Math.floor(s.length / 2);
  return s.length % 2 ? s[mid] : (s[mid - 1] + s[mid]) / 2;
}

/** Median of several tiny requests on a warm connection (the first one pays for DNS + TLS). */
async function measureLatency(samples = 6): Promise<number> {
  const times: number[] = [];
  for (let i = 0; i < samples; i++) {
    const start = performance.now();
    try {
      const res = await fetch(`${BASE}/__down?bytes=0`, { signal: AbortSignal.timeout(5000), cache: 'no-store' });
      await res.arrayBuffer();
      if (i > 0 && res.ok) times.push(performance.now() - start);
    } catch { /* lost sample */ }
  }
  const m = median(times);
  return m < 0 ? -1 : Math.round(m);
}

/** Download for at most `maxMs`, counting bytes after the first one arrives. */
async function measureDownload(bytes = 25_000_000, maxMs = 10_000): Promise<number> {
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), REQUEST_TIMEOUT_MS);
  let received = 0;
  let first = 0;
  try {
    const res = await fetch(`${BASE}/__down?bytes=${bytes}`, { signal: ctrl.signal, cache: 'no-store' });
    if (!res.ok || !res.body) throw new Error(`HTTP ${res.status}`);
    const reader = res.body.getReader();
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      if (!first) first = performance.now();
      received += value.byteLength;
      if (performance.now() - first > maxMs) {
        await reader.cancel();
        break;
      }
    }
  } catch (err) {
    if (!received) throw err;
  } finally {
    clearTimeout(timer);
  }
  return mbps(received, performance.now() - first);
}

async function measureUpload(bytes = 10_000_000): Promise<number> {
  const payload = new Uint8Array(bytes);
  const start = performance.now();
  const res = await fetch(`${BASE}/__up`, {
    method: 'POST',
    body: payload,
    signal: AbortSignal.timeout(30_000),
    headers: { 'Content-Type': 'application/octet-stream' },
  });
  await res.arrayBuffer();
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return mbps(bytes, performance.now() - start);
}

/** Run the three phases in order; throws only if every phase failed. */
export async function runSpeedTest(onPhase?: (phase: SpeedPhase) => void): Promise<SpeedResult> {
  onPhase?.('latency');
  const latency = await measureLatency();
  onPhase?.('download');
  const download = await measureDownload().catch(() => 0);
  onPhase?.('upload');
  const upload = await measureUpload().catch(() => 0);
  if (latency < 0 && download === 0 && upload === 0) {
    throw new Error('speed.err.unreachable');
  }
  return { download, upload, latency };
}

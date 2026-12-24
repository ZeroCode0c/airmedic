import { writable } from 'svelte/store';
import { lastTick, history } from './sse';
import type { BandwidthPoint, LatencyPoint } from '$lib/types';

const MAX_POINTS = 720;

export const bandwidthHistory = writable<BandwidthPoint[]>([]);
export const latencyHistory = writable<LatencyPoint[]>([]);
export const peakDownload = writable(0);
export const totalRx = writable('0 B');
export const totalTx = writable('0 B');

history.subscribe((h) => {
  if (!h) return;
  const bw = (h.bandwidth ?? []).slice(-MAX_POINTS);
  bandwidthHistory.set(bw);
  latencyHistory.set((h.latency ?? []).slice(-MAX_POINTS));
  peakDownload.set(bw.reduce((m, p) => Math.max(m, p.downloadMbps), 0));
  if (h.totalRx) totalRx.set(h.totalRx);
  if (h.totalTx) totalTx.set(h.totalTx);
});

lastTick.subscribe((tick) => {
  if (!tick) return;

  bandwidthHistory.update((h) => {
    if (h.length && h[h.length - 1].timestamp >= tick.bw.timestamp) return h;
    const next = [...h, tick.bw];
    return next.length > MAX_POINTS ? next.slice(-MAX_POINTS) : next;
  });

  latencyHistory.update((h) => {
    if (h.length && h[h.length - 1].timestamp >= tick.lat.timestamp) return h;
    const next = [...h, tick.lat];
    return next.length > MAX_POINTS ? next.slice(-MAX_POINTS) : next;
  });

  peakDownload.update((p) => Math.max(p, tick.bw.downloadMbps));
  totalRx.set(tick.totalRx);
  totalTx.set(tick.totalTx);
});

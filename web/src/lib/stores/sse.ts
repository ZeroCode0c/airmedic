import { writable } from 'svelte/store';
import { unauthorized } from '$lib/api';
import type { TickEvent, InfoEvent, AlertEvent, HistoryEvent } from '$lib/types';

export const connected = writable(false);
export const lastTick = writable<TickEvent | null>(null);
export const history = writable<HistoryEvent | null>(null);
export const info = writable<InfoEvent | null>(null);
export const alertLog = writable<AlertEvent[]>([]);

let retryDelay = 1000;
const MAX_DELAY = 30000;
let source: EventSource | null = null;
let retryTimer: ReturnType<typeof setTimeout> | null = null;

function parse<T>(e: MessageEvent): T | null {
  try {
    return JSON.parse(e.data) as T;
  } catch {
    return null;
  }
}

export function connectSSE() {
  if (source) return;
  if (retryTimer) {
    clearTimeout(retryTimer);
    retryTimer = null;
  }
  const es = new EventSource('/events');
  source = es;

  es.onopen = () => {
    connected.set(true);
    unauthorized.set(false);
    retryDelay = 1000;
  };

  // Sent once per connection; replaces (never appends to) the local history,
  // so a reconnect does not duplicate points.
  es.addEventListener('history', (e) => {
    const data = parse<HistoryEvent>(e as MessageEvent);
    if (data) history.set(data);
  });

  es.addEventListener('tick', (e) => {
    const data = parse<TickEvent>(e as MessageEvent);
    if (data) lastTick.set(data);
  });

  es.addEventListener('info', (e) => {
    const data = parse<InfoEvent>(e as MessageEvent);
    if (data) info.set(data);
  });

  es.addEventListener('alert', (e) => {
    const data = parse<{ log?: AlertEvent[] }>(e as MessageEvent);
    if (data) alertLog.set(data.log ?? []);
  });

  es.onerror = async () => {
    connected.set(false);
    es.close();
    source = null;
    // EventSource hides the HTTP status: ask the API whether the session is gone.
    try {
      const res = await fetch('/api/status', { credentials: 'same-origin' });
      if (res.status === 401) unauthorized.set(true);
    } catch { /* server down: keep retrying */ }
    retryTimer = setTimeout(connectSSE, retryDelay);
    retryDelay = Math.min(retryDelay * 2, MAX_DELAY);
  };
}

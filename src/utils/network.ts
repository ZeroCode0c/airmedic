import { platform, networkInterfaces } from 'os';
import { readFile } from 'fs/promises';
import { run } from './exec.js';
import { parsePingAverage, parsePingTimes, parseProcNetRoute } from './parse.js';

const os = platform();

function pingArgs(host: string, count: number, timeoutS: number): string[] {
  if (os === 'win32') return ['-n', String(count), '-w', String(timeoutS * 1000), host];
  // macOS: -W is in milliseconds; Linux: seconds.
  if (os === 'darwin') return ['-c', String(count), '-W', String(timeoutS * 1000), host];
  return ['-c', String(count), '-W', String(timeoutS), host];
}

/** Average RTT in ms over `count` pings, or -1 when nothing answered. */
export async function getLatency(host = '1.1.1.1', count = 3): Promise<number> {
  const out = await run('ping', pingArgs(host, count, 2), (count + 3) * 2000);
  return parsePingAverage(out) ?? -1;
}

/** One ping; RTT in ms or -1. */
export async function pingOnce(host = '1.1.1.1'): Promise<number> {
  const out = await run('ping', pingArgs(host, 1, 2), 5000);
  const t = parsePingTimes(out)[0];
  return t === undefined ? -1 : Math.round(t);
}

/** Interface that carries the default route ('' when unknown). */
export async function getDefaultInterface(): Promise<string> {
  if (os === 'linux') {
    try {
      return parseProcNetRoute(await readFile('/proc/net/route', 'utf-8'));
    } catch {
      return '';
    }
  }
  if (os === 'darwin') {
    const out = await run('route', ['-n', 'get', 'default']);
    return out.match(/interface:\s*(\S+)/)?.[1] ?? '';
  }
  return '';
}

/** IPv4 address used to reach the internet (not docker/VPN). */
export async function getLocalIP(): Promise<string> {
  if (os === 'linux') {
    const out = await run('ip', ['-4', 'route', 'get', '1.1.1.1']);
    const m = out.match(/\bsrc\s+([\d.]+)/);
    if (m) return m[1];
  }
  if (os === 'win32') {
    const out = await run('route', ['print', '-4', '0.0.0.0']);
    // "0.0.0.0  0.0.0.0  <gateway>  <interface ip>  <metric>"
    const rows = [...out.matchAll(/^\s*0\.0\.0\.0\s+0\.0\.0\.0\s+([\d.]+)\s+([\d.]+)\s+(\d+)/gm)]
      .sort((a, b) => parseInt(a[3], 10) - parseInt(b[3], 10));
    if (rows[0]) return rows[0][2];
  }
  const iface = await getDefaultInterface();
  const all = networkInterfaces();
  const pick = (name: string) => all[name]?.find(a => a.family === 'IPv4' && !a.internal)?.address ?? '';
  if (iface && pick(iface)) return pick(iface);
  for (const name of Object.keys(all)) {
    const addr = pick(name);
    if (addr) return addr;
  }
  return '';
}

export async function getGateway(): Promise<string> {
  if (os === 'win32') {
    const out = await run('route', ['print', '-4', '0.0.0.0']);
    const rows = [...out.matchAll(/^\s*0\.0\.0\.0\s+0\.0\.0\.0\s+([\d.]+)\s+([\d.]+)\s+(\d+)/gm)]
      .sort((a, b) => parseInt(a[3], 10) - parseInt(b[3], 10));
    return rows[0]?.[1] ?? '';
  }
  if (os === 'darwin') {
    const out = await run('route', ['-n', 'get', 'default']);
    return out.match(/gateway:\s*([\d.]+)/)?.[1] ?? '';
  }
  const out = await run('ip', ['-4', 'route', 'show', 'default']);
  return out.match(/via\s+([\d.]+)/)?.[1] ?? '';
}

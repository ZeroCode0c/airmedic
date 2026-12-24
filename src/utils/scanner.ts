import { platform } from 'os';
import { run } from './exec.js';

const os = platform();

export interface NetworkDevice {
  ip: string;
  mac: string;
  hostname: string;
  type: string;
}

const BROADCAST = /^(ff[:-]){5}ff$/i;

function isUsableMac(mac: string): boolean {
  const m = mac.toLowerCase();
  if (BROADCAST.test(m) || /^(00[:-]){5}00$/.test(m)) return false;
  // Multicast addresses (01:00:5e…, 33:33…) are not devices.
  return (parseInt(m.slice(0, 2), 16) & 1) === 0;
}

/** `ip neigh show` (Linux). */
export function parseIpNeigh(out: string): NetworkDevice[] {
  const devices: NetworkDevice[] = [];
  for (const line of out.split('\n')) {
    const m = line.match(/^(\d{1,3}(?:\.\d{1,3}){3})\s+dev\s+\S+.*?\blladdr\s+([\da-f:]{17})\s+(\S+)/i);
    if (m && m[3] !== 'FAILED' && isUsableMac(m[2])) {
      devices.push({ ip: m[1], mac: m[2].toLowerCase(), hostname: '', type: guessVendor(m[2]) });
    }
  }
  return devices;
}

/** `arp -a` on macOS/BSD/Linux: `host (1.2.3.4) at aa:bb:… on en0`. */
export function parseArpUnix(out: string): NetworkDevice[] {
  const devices: NetworkDevice[] = [];
  for (const line of out.split('\n')) {
    const m = line.match(/^(\S+)\s+\(([\d.]+)\)\s+at\s+([\da-f:]+)/i);
    if (!m) continue;
    // macOS drops leading zeros (a:b:c…); normalise.
    const mac = m[3].split(':').map(p => p.padStart(2, '0')).join(':').toLowerCase();
    if (mac.length === 17 && isUsableMac(mac)) {
      devices.push({ ip: m[2], mac, hostname: m[1] === '?' ? '' : m[1], type: guessVendor(mac) });
    }
  }
  return devices;
}

/** `arp -a` on Windows: `  192.168.1.1   aa-bb-cc-dd-ee-ff   dynamic`. */
export function parseArpWindows(out: string): NetworkDevice[] {
  const devices: NetworkDevice[] = [];
  for (const line of out.split(/\r?\n/)) {
    const m = line.match(/^\s*([\d.]+)\s+([\da-f]{2}(?:-[\da-f]{2}){5})\s+\S+/i);
    if (m && isUsableMac(m[2])) {
      const mac = m[2].replace(/-/g, ':').toLowerCase();
      devices.push({ ip: m[1], mac, hostname: '', type: guessVendor(mac) });
    }
  }
  return devices;
}

export async function scanNetwork(): Promise<NetworkDevice[]> {
  let devices: NetworkDevice[] = [];
  if (os === 'linux') {
    devices = parseIpNeigh(await run('ip', ['-4', 'neigh', 'show']));
    if (devices.length === 0) devices = parseArpUnix(await run('arp', ['-a']));
  } else if (os === 'win32') {
    devices = parseArpWindows(await run('arp', ['-a']));
    await Promise.all(devices.slice(0, 32).map(async dev => {
      const out = await run('nbtstat', ['-A', dev.ip], 5000);
      const m = out.match(/^\s*(\S+)\s+<00>\s+UNIQUE/m);
      if (m) dev.hostname = m[1].toLowerCase();
    }));
  } else {
    devices = parseArpUnix(await run('arp', ['-a']));
  }
  // One entry per IP (the same host can appear on two interfaces).
  const seen = new Map<string, NetworkDevice>();
  for (const d of devices) if (!seen.has(d.ip)) seen.set(d.ip, d);
  return [...seen.values()].sort((a, b) => ipKey(a.ip) - ipKey(b.ip));
}

function ipKey(ip: string): number {
  return ip.split('.').reduce((acc, p) => acc * 256 + (parseInt(p, 10) || 0), 0);
}

/** Vendor from a few common OUI prefixes; locally administered MACs are randomised. */
export function guessVendor(mac: string): string {
  const hex = mac.replace(/[-:]/g, '').toUpperCase();
  if ((parseInt(hex.slice(0, 2), 16) & 2) === 2) return 'Private (random MAC)';
  const oui: Record<string, string> = {
    'A4C3F0': 'Apple', 'A860B6': 'Apple', '3C22FB': 'Apple',
    'DC56E7': 'Apple', 'F0D1A9': 'Apple', '6C96CF': 'Apple',
    'B868A3': 'Samsung', 'A890CE': 'Samsung', '84119E': 'Samsung',
    'E8610D': 'Google', 'F4F5D8': 'Google', '54609A': 'Google',
    '5C8D4E': 'Amazon', 'FC65DE': 'Amazon', 'A002DC': 'Amazon',
    'B0A737': 'Roku', '88DE7C': 'TP-Link', 'E894F6': 'TP-Link',
    '44D9E7': 'Ubiquiti', '802AA8': 'Ubiquiti',
    '001A2B': 'Cisco', '00264A': 'Cisco',
    'B827EB': 'Raspberry Pi', 'DCA632': 'Raspberry Pi', 'E45F01': 'Raspberry Pi',
  };
  return oui[hex.slice(0, 6)] ?? 'Unknown';
}

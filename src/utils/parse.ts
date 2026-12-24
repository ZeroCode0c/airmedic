// Pure parsers for the output of system tools. They take strings and return
// data, so every one of them is unit-tested against captured output.

/**
 * Split one line of `nmcli -t` output. nmcli escapes ':' and '\' inside a
 * field with a backslash (BSSIDs and SSIDs contain colons), so a plain
 * `split(':')` breaks them apart.
 */
export function splitNmcli(line: string): string[] {
  const fields: string[] = [];
  let cur = '';
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (ch === '\\' && i + 1 < line.length) {
      cur += line[++i];
    } else if (ch === ':') {
      fields.push(cur);
      cur = '';
    } else {
      cur += ch;
    }
  }
  fields.push(cur);
  return fields;
}

export interface ScanEntry {
  inUse: boolean;
  ssid: string;
  signalPercent: number | null;
  channel: number | null;
  freqMhz: number | null;
  security: string;
  bssid: string;
}

/** Parse `nmcli -t -f IN-USE,SSID,SIGNAL,CHAN,FREQ,SECURITY,BSSID dev wifi list`. */
export function parseNmcliWifiList(out: string): ScanEntry[] {
  const entries: ScanEntry[] = [];
  for (const line of out.split('\n')) {
    if (!line.trim()) continue;
    const f = splitNmcli(line);
    if (f.length < 7) continue;
    const [inUse, ssid, signal, chan, freq, security, bssid] = f;
    entries.push({
      inUse: inUse.trim() === '*',
      ssid,
      signalPercent: toInt(signal),
      channel: toInt(chan),
      freqMhz: toInt(freq),
      security: security === '--' ? '' : security,
      bssid,
    });
  }
  return entries;
}

/**
 * NetworkManager derives its 0–100 "SIGNAL" from dBm with a linear scale
 * between -100 dBm (0 %) and -40 dBm (100 %). This inverts it.
 */
export function nmQualityToDbm(percent: number): number {
  const p = Math.min(100, Math.max(0, percent));
  return Math.round(-40 - ((100 - p) * 60) / 100);
}

/** Parse /proc/net/wireless; returns dBm per interface. */
export function parseProcNetWireless(out: string): Record<string, number> {
  const result: Record<string, number> = {};
  for (const line of out.split('\n')) {
    const m = line.match(/^\s*([^\s:]+):\s+\S+\s+[-\d.]+\.?\s+(-?\d+)\.?/);
    if (m) {
      const level = parseInt(m[2], 10);
      // Some drivers report an unsigned byte (e.g. 192 = -64 dBm).
      const dbm = level > 63 ? level - 256 : level;
      if (dbm < 0) result[m[1]] = dbm;
    }
  }
  return result;
}

/** Parse `iw dev <iface> link`. */
export function parseIwLink(out: string): { ssid: string; signal: number | null; freqMhz: number | null; bitrate: string } {
  const ssid = out.match(/^\s*SSID:\s*(.+)$/m)?.[1]?.trim() ?? '';
  const sig = out.match(/signal:\s*(-?\d+)\s*dBm/);
  const freq = out.match(/freq:\s*(\d+)/);
  const rate = out.match(/tx bitrate:\s*([\d.]+\s*\S+)/);
  return {
    ssid,
    signal: sig ? parseInt(sig[1], 10) : null,
    freqMhz: freq ? parseInt(freq[1], 10) : null,
    bitrate: rate?.[1] ?? '',
  };
}

/** Wi-Fi channel number from a centre frequency in MHz. */
export function freqToChannel(mhz: number): number | null {
  if (mhz === 2484) return 14;
  if (mhz >= 2412 && mhz <= 2472) return (mhz - 2407) / 5;
  if (mhz >= 5160 && mhz <= 5885) return (mhz - 5000) / 5;
  if (mhz >= 5955 && mhz <= 7115) return (mhz - 5950) / 5;
  return null;
}

export type Band = '2.4' | '5' | '6' | '';

export function bandOf(channel: number | null, freqMhz?: number | null): Band {
  if (freqMhz) {
    if (freqMhz < 3000) return '2.4';
    if (freqMhz < 5925) return '5';
    return '6';
  }
  if (!channel) return '';
  return channel <= 14 ? '2.4' : '5';
}

/**
 * Average round-trip time from a multi-packet ping summary, or null.
 * Handles Linux/macOS (`min/avg/max`) and Windows in any language
 * (`Minimum = 1ms, Maximum = 3ms, Average = 2ms` / `Mínimo = 1ms, …, Media = 2ms`):
 * the average is the last `= Nms` on the summary line.
 */
export function parsePingAverage(out: string): number | null {
  const unix = out.match(/=\s*[\d.]+\/([\d.]+)\/[\d.]+/);
  if (unix) return Math.round(parseFloat(unix[1]));
  const lines = out.split(/\r?\n/).filter(l => (l.match(/=\s*\d+\s*ms/gi) ?? []).length >= 3);
  const summary = lines.at(-1);
  if (summary) {
    const all = [...summary.matchAll(/=\s*(\d+)\s*ms/gi)];
    return parseInt(all[all.length - 1][1], 10);
  }
  const times = parsePingTimes(out);
  if (times.length) return Math.round(times.reduce((a, b) => a + b, 0) / times.length);
  return null;
}

/** Every per-reply time in a ping output (`time=12.3 ms`, `tiempo<1m`, `Zeit=4ms`). */
export function parsePingTimes(out: string): number[] {
  const times: number[] = [];
  for (const m of out.matchAll(/(?:time|tiempo|zeit|temps|tempo|durée)\s*([=<])\s*([\d.,]+)\s*ms/gi)) {
    const v = parseFloat(m[2].replace(',', '.'));
    times.push(m[1] === '<' ? Math.min(v, 1) : v);
  }
  return times;
}

/** Name of the interface that holds the IPv4 default route, from /proc/net/route. */
export function parseProcNetRoute(out: string): string {
  let best = '';
  let bestMetric = Infinity;
  for (const line of out.split('\n').slice(1)) {
    const f = line.trim().split(/\s+/);
    if (f.length < 8) continue;
    const [iface, dest, , flags, , , metric, mask] = f;
    const up = (parseInt(flags, 16) & 1) === 1;
    if (dest === '00000000' && mask === '00000000' && up) {
      const m = parseInt(metric, 10);
      if (m < bestMetric) {
        best = iface;
        bestMetric = m;
      }
    }
  }
  return best;
}

/** Byte counters from /proc/net/dev, keyed by interface. */
export function parseProcNetDev(out: string): Record<string, { rx: number; tx: number }> {
  const result: Record<string, { rx: number; tx: number }> = {};
  for (const line of out.split('\n')) {
    const m = line.match(/^\s*([^\s:]+):\s*(\d+)(?:\s+\d+){7}\s+(\d+)/);
    if (m) result[m[1]] = { rx: parseInt(m[2], 10), tx: parseInt(m[3], 10) };
  }
  return result;
}

/** Interfaces whose traffic is already counted on a physical interface. */
export function isVirtualInterface(name: string): boolean {
  return /^(lo|docker\d*|br-|virbr|veth|vnet|tailscale|tun|tap|wg|zt|utun|vmnet|vboxnet|cni|flannel|cali|kube|podman|lxc|lxd)/i.test(name);
}

/** Nameservers from resolv.conf, IPv4 and IPv6, without duplicates. */
export function parseResolvConf(out: string): string[] {
  const servers: string[] = [];
  for (const m of out.matchAll(/^\s*nameserver\s+(\S+)/gm)) {
    const s = m[1].replace(/%.*$/, '');
    if (!servers.includes(s)) servers.push(s);
  }
  return servers;
}

/** DNS servers from `resolvectl dns` (`Link 3 (wlan0): 1.1.1.1 8.8.8.8`). */
export function parseResolvectlDns(out: string): string[] {
  const servers: string[] = [];
  for (const line of out.split('\n')) {
    const idx = line.indexOf('):');
    const rest = idx >= 0 ? line.slice(idx + 2) : line.startsWith('Global:') ? line.slice(7) : '';
    for (const s of rest.trim().split(/\s+/)) {
      const addr = s.replace(/#.*$/, '').replace(/%.*$/, '');
      if (addr && !servers.includes(addr)) servers.push(addr);
    }
  }
  return servers;
}

/** Escape a value for a `WIFI:` QR payload (`\ ; , : "` must be escaped). */
export function escapeWifiValue(value: string): string {
  return value.replace(/([\\;,:"])/g, '\\$1');
}

export type WifiAuth = 'WPA' | 'WEP' | 'nopass';

export function wifiAuthType(security: string, password: string): WifiAuth {
  if (!password) return 'nopass';
  const s = security.toLowerCase();
  if (s.includes('wep')) return 'WEP';
  return 'WPA'; // WPA, WPA2, WPA3, SAE and unknown-but-protected all use T:WPA.
}

/** Build the standard `WIFI:` payload that phone cameras understand. */
export function wifiQrPayload(ssid: string, password: string, security = '', hidden = false): string {
  const auth = wifiAuthType(security, password);
  let s = `WIFI:T:${auth};S:${escapeWifiValue(ssid)};`;
  if (auth !== 'nopass') s += `P:${escapeWifiValue(password)};`;
  if (hidden) s += 'H:true;';
  return s + ';';
}

function toInt(v: string | undefined): number | null {
  if (v === undefined) return null;
  const n = parseInt(v, 10);
  return Number.isFinite(n) ? n : null;
}

import { platform } from 'os';
import { readFile } from 'fs/promises';
import { run } from './exec.js';
import {
  splitNmcli, parseNmcliWifiList, nmQualityToDbm, parseProcNetWireless, parseIwLink,
  freqToChannel, bandOf, type Band, type ScanEntry,
} from './parse.js';

const os = platform();

export interface WifiInfo {
  ssid: string;
  iface: string;
  /** dBm, or null when the platform did not report it. */
  signal: number | null;
  channel: number | null;
  band: Band;
  security: string;
  bssid: string;
  radioType: string;
  /** Channels of the other access points in range (for congestion), when known. */
  neighborChannels: number[] | null;
}

export interface SavedNetwork {
  name: string;
  security: string;
}

export type SignalQuality = 'excellent' | 'good' | 'fair' | 'weak' | 'very_weak' | 'unknown';

export function signalQuality(dbm: number | null): SignalQuality {
  if (dbm === null || !Number.isFinite(dbm) || dbm >= 0) return 'unknown';
  if (dbm >= -50) return 'excellent';
  if (dbm >= -60) return 'good';
  if (dbm >= -70) return 'fair';
  if (dbm >= -80) return 'weak';
  return 'very_weak';
}

/** Windows reports 0–100 %; it maps linearly to -100…-50 dBm. */
export function percentToDbm(percent: number): number {
  return Math.round(percent / 2 - 100);
}

export type CongestionLevel = 'low' | 'medium' | 'high' | 'unknown';

/**
 * Count access points that share (5/6 GHz) or overlap (2.4 GHz, within 4
 * channels) the current channel. Without a scan, nothing can be said.
 */
export function estimateCongestion(
  channel: number | null,
  band: Band,
  neighborChannels: number[] | null,
): { level: CongestionLevel; count: number } {
  if (!channel || !neighborChannels) return { level: 'unknown', count: 0 };
  const b = band || bandOf(channel);
  const count = neighborChannels.filter(c =>
    b === '2.4' ? c <= 14 && Math.abs(c - channel) < 5 : c === channel,
  ).length;
  const level: CongestionLevel = count <= 2 ? 'low' : count <= 6 ? 'medium' : 'high';
  return { level, count };
}

const EMPTY: WifiInfo = {
  ssid: '', iface: '', signal: null, channel: null, band: '', security: '',
  bssid: '', radioType: '', neighborChannels: null,
};

// ── Linux (NetworkManager) ─────────────────────────────────────────

async function linuxWifiDevice(): Promise<{ iface: string; connection: string }> {
  const out = await run('nmcli', ['-t', '-f', 'DEVICE,TYPE,STATE,CONNECTION', 'device']);
  let fallback = { iface: '', connection: '' };
  for (const line of out.split('\n')) {
    const [dev, type, state, conn] = splitNmcli(line);
    if (type !== 'wifi') continue;
    if (state === 'connected') return { iface: dev, connection: conn ?? '' };
    if (!fallback.iface) fallback = { iface: dev, connection: '' };
  }
  return fallback;
}

async function linuxScan(): Promise<ScanEntry[]> {
  // --rescan no: use the cached scan instead of blocking for several seconds.
  const out = await run('nmcli', [
    '-t', '-f', 'IN-USE,SSID,SIGNAL,CHAN,FREQ,SECURITY,BSSID', 'device', 'wifi', 'list', '--rescan', 'no',
  ]);
  return parseNmcliWifiList(out);
}

async function linuxSignal(iface: string): Promise<{ dbm: number | null; bitrate: string }> {
  try {
    const levels = parseProcNetWireless(await readFile('/proc/net/wireless', 'utf-8'));
    if (iface && levels[iface] !== undefined) {
      const iw = iface ? parseIwLink(await run('iw', ['dev', iface, 'link'])) : null;
      return { dbm: levels[iface], bitrate: iw?.bitrate ?? '' };
    }
  } catch { /* not available */ }
  if (iface) {
    const iw = parseIwLink(await run('iw', ['dev', iface, 'link']));
    if (iw.signal !== null) return { dbm: iw.signal, bitrate: iw.bitrate };
  }
  return { dbm: null, bitrate: '' };
}

async function linuxGetInfo(): Promise<WifiInfo> {
  const [{ iface }, scan] = await Promise.all([linuxWifiDevice(), linuxScan()]);
  const active = scan.find(e => e.inUse);
  const sig = await linuxSignal(iface);
  const signal = sig.dbm ?? (active?.signalPercent != null ? nmQualityToDbm(active.signalPercent) : null);
  const channel = active?.channel ?? (active?.freqMhz ? freqToChannel(active.freqMhz) : null);
  const others = scan.filter(e => !e.inUse && e.channel);
  return {
    ...EMPTY,
    ssid: active?.ssid ?? '',
    iface,
    signal,
    channel,
    band: bandOf(channel, active?.freqMhz),
    security: active?.security ?? '',
    bssid: active?.bssid ?? '',
    radioType: sig.bitrate,
    neighborChannels: scan.length ? others.map(e => e.channel as number) : null,
  };
}

async function linuxWifiConnections(): Promise<string[]> {
  const out = await run('nmcli', ['-t', '-f', 'NAME,TYPE', 'connection', 'show']);
  return out
    .split('\n')
    .map(splitNmcli)
    .filter(f => f[1] === '802-11-wireless')
    .map(f => f[0]);
}

function nmGet(out: string): string {
  return splitNmcli(out).join(':');
}

/** NetworkManager connection for a name that may be a connection name or an SSID. */
async function linuxResolveConnection(nameOrSsid: string): Promise<string> {
  const conns = await linuxWifiConnections();
  if (conns.includes(nameOrSsid)) return nameOrSsid;
  for (const c of conns) {
    const ssid = nmGet(await run('nmcli', ['-g', '802-11-wireless.ssid', 'connection', 'show', 'id', c]));
    if (ssid === nameOrSsid) return c;
  }
  return '';
}

async function linuxGetPassword(ssid: string): Promise<string> {
  const { connection } = await linuxWifiDevice();
  let conn = '';
  if (connection) {
    const activeSsid = nmGet(await run('nmcli', ['-g', '802-11-wireless.ssid', 'connection', 'show', 'id', connection]));
    if (activeSsid === ssid || connection === ssid) conn = connection;
  }
  if (!conn) conn = await linuxResolveConnection(ssid);
  if (!conn) return '';
  const psk = nmGet(await run('nmcli', ['-s', '-g', '802-11-wireless-security.psk', 'connection', 'show', 'id', conn]));
  if (psk) return psk;
  return nmGet(await run('nmcli', ['-s', '-g', '802-11-wireless-security.wep-key0', 'connection', 'show', 'id', conn]));
}

async function linuxSecurityOf(name: string): Promise<string> {
  const conn = await linuxResolveConnection(name);
  if (!conn) return '';
  const km = nmGet(await run('nmcli', ['-g', '802-11-wireless-security.key-mgmt', 'connection', 'show', 'id', conn]));
  if (!km) return '';
  if (km === 'none') return 'WEP';
  if (km === 'sae') return 'WPA3';
  return km.startsWith('wpa') ? 'WPA2' : km;
}

async function linuxListNetworks(): Promise<SavedNetwork[]> {
  const conns = await linuxWifiConnections();
  return conns.map(name => ({ name, security: '' }));
}

// ── macOS ──────────────────────────────────────────────────────────

const AIRPORT = '/System/Library/PrivateFrameworks/Apple80211.framework/Versions/Current/Resources/airport';

async function macWifiIface(): Promise<string> {
  const out = await run('networksetup', ['-listallhardwareports']);
  const m = out.match(/Hardware Port:\s*(?:Wi-Fi|AirPort)\s*\n\s*Device:\s*(\S+)/);
  return m?.[1] ?? 'en0';
}

async function macGetInfo(): Promise<WifiInfo> {
  const iface = await macWifiIface();

  // airport was removed in macOS 14.4; use it only when it still exists.
  const air = await run(AIRPORT, ['-I']);
  if (air && /\bSSID:/.test(air)) {
    const get = (key: string) => air.match(new RegExp(`^\\s*${key}:\\s*(.+)$`, 'm'))?.[1]?.trim() ?? '';
    const rssi = parseInt(get('agrCtlRSSI'), 10);
    const channel = parseInt(get('channel'), 10) || null;
    return {
      ...EMPTY,
      iface,
      ssid: get('SSID'),
      signal: Number.isFinite(rssi) && rssi < 0 ? rssi : null,
      channel,
      band: bandOf(channel),
      bssid: get('BSSID'),
      security: get('link auth'),
      radioType: get('lastTxRate') ? `${get('lastTxRate')} Mbps` : '',
    };
  }

  const info: WifiInfo = { ...EMPTY, iface };
  const sp = await run('system_profiler', ['SPAirPortDataType', '-json'], 20_000);
  try {
    type Net = Record<string, string | number | undefined>;
    const data = JSON.parse(sp) as { SPAirPortDataType?: { spairport_airport_interfaces?: (Record<string, unknown>)[] }[] };
    const ifaces = data.SPAirPortDataType?.[0]?.spairport_airport_interfaces ?? [];
    const cur = ifaces.find(i => i._name === iface) ?? ifaces[0];
    const net = cur?.spairport_current_network_information as Net | undefined;
    if (net) {
      const name = String(net._name ?? '');
      if (name && name !== '<redacted>') info.ssid = name;
      const sig = String(net.spairport_signal_noise ?? '').match(/(-\d+)\s*dBm/);
      if (sig) info.signal = parseInt(sig[1], 10);
      const ch = String(net.spairport_network_channel ?? '').match(/^(\d+)/);
      if (ch) info.channel = parseInt(ch[1], 10);
      const band = String(net.spairport_network_channel ?? '').match(/(2|5|6)\s*GHz/);
      info.band = band ? (band[1] === '2' ? '2.4' : (band[1] as Band)) : bandOf(info.channel);
      info.security = String(net.spairport_security_mode ?? '')
        .replace(/^spairport_security_mode_/, '').replace(/_/g, ' ').toUpperCase();
      info.radioType = String(net.spairport_network_phymode ?? '');
    }
    const others = cur?.spairport_airport_other_local_wireless_networks as Net[] | undefined;
    if (Array.isArray(others)) {
      info.neighborChannels = others
        .map(o => parseInt(String(o.spairport_network_channel ?? ''), 10))
        .filter(Number.isFinite);
    }
  } catch { /* no JSON */ }

  if (!info.ssid) {
    const out = await run('networksetup', ['-getairportnetwork', iface]);
    const m = out.match(/Current Wi-Fi Network:\s*(.+)/);
    if (m) info.ssid = m[1].trim();
  }
  if (!info.ssid) {
    const out = await run('ipconfig', ['getsummary', iface]);
    const m = out.match(/^\s*SSID\s*:\s*(.+)$/m);
    if (m && m[1].trim() !== '<redacted>') info.ssid = m[1].trim();
  }
  return info;
}

async function macGetPassword(ssid: string): Promise<string> {
  return run('security', ['find-generic-password', '-wa', ssid, '-D', 'AirPort network password'], 60_000);
}

async function macListNetworks(): Promise<SavedNetwork[]> {
  const out = await run('networksetup', ['-listpreferredwirelessnetworks', await macWifiIface()]);
  return out
    .split('\n')
    .slice(1)
    .map(l => l.trim())
    .filter(Boolean)
    .map(name => ({ name, security: '' }));
}

// ── Windows (netsh; field names vary with the system language) ────

function netshField(out: string, names: string[]): string {
  for (const name of names) {
    const m = out.match(new RegExp(`^\\s*${name}\\s*:\\s*(.+)$`, 'mi'));
    if (m) return m[1].trim();
  }
  return '';
}

async function winGetInfo(): Promise<WifiInfo> {
  const out = await run('netsh', ['wlan', 'show', 'interfaces']);
  const percent = parseInt(netshField(out, ['Signal', 'Señal', 'Signal(?:qualität)?', 'Sinal']).replace('%', ''), 10);
  const channel = parseInt(netshField(out, ['Channel', 'Canal', 'Kanal']), 10) || null;
  const bands = netshField(out, ['Band', 'Banda']);
  const neighbors = await run('netsh', ['wlan', 'show', 'networks', 'mode=bssid']);
  const chans = [...neighbors.matchAll(/^\s*(?:Channel|Canal|Kanal)\s*:\s*(\d+)/gim)].map(m => parseInt(m[1], 10));
  const bssid = netshField(out, ['BSSID', 'AP BSSID']);
  // The connected AP shows up in the scan too; drop one entry on our channel.
  const idx = channel ? chans.indexOf(channel) : -1;
  if (idx >= 0) chans.splice(idx, 1);
  return {
    ...EMPTY,
    iface: netshField(out, ['Name', 'Nombre', 'Nom']),
    ssid: netshField(out, ['SSID']),
    signal: Number.isFinite(percent) ? percentToDbm(percent) : null,
    channel,
    band: /2[.,]4/.test(bands) ? '2.4' : /\b5\b/.test(bands) ? '5' : /\b6\b/.test(bands) ? '6' : bandOf(channel),
    bssid,
    security: netshField(out, ['Authentication', 'Autenticación', 'Authentification', 'Authentifizierung']),
    radioType: netshField(out, ['Radio type', 'Tipo de radio', 'Type de radio', 'Funktyp']),
    neighborChannels: neighbors ? chans : null,
  };
}

async function winGetPassword(ssid: string): Promise<string> {
  const out = await run('netsh', ['wlan', 'show', 'profile', `name=${ssid}`, 'key=clear']);
  return netshField(out, ['Key Content', 'Contenido de la clave', 'Contenu de la clé', 'Schlüsselinhalt']);
}

async function winSecurityOf(ssid: string): Promise<string> {
  const out = await run('netsh', ['wlan', 'show', 'profile', `name=${ssid}`]);
  return netshField(out, ['Authentication', 'Autenticación', 'Authentification', 'Authentifizierung']);
}

async function winListNetworks(): Promise<SavedNetwork[]> {
  const out = await run('netsh', ['wlan', 'show', 'profiles']);
  const re = /^\s*(?:All User Profile|Perfil de todos los usuarios|Profil Tous les utilisateurs|Profil für alle Benutzer|Current User Profile|Perfil de usuario actual)\s*:\s*(.+)$/gim;
  return [...out.matchAll(re)].map(m => ({ name: m[1].trim(), security: '' }));
}

// ── Public API ─────────────────────────────────────────────────────

export async function getWifiInfo(): Promise<WifiInfo> {
  if (os === 'darwin') return macGetInfo();
  if (os === 'linux') return linuxGetInfo();
  if (os === 'win32') return winGetInfo();
  return { ...EMPTY };
}

export async function getSSID(): Promise<string> {
  return (await getWifiInfo()).ssid;
}

export async function getPassword(ssid?: string): Promise<string> {
  const name = ssid || await getSSID();
  if (!name) throw new Error('not-connected');
  if (os === 'darwin') return macGetPassword(name);
  if (os === 'linux') return linuxGetPassword(name);
  return winGetPassword(name);
}

/** Security of a saved network ("WPA2", "WEP", "" if unknown or open). */
export async function getNetworkSecurity(name: string): Promise<string> {
  if (os === 'linux') return linuxSecurityOf(name);
  if (os === 'win32') return winSecurityOf(name);
  return '';
}

export async function listSavedNetworks(): Promise<SavedNetwork[]> {
  if (os === 'darwin') return macListNetworks();
  if (os === 'linux') return linuxListNetworks();
  return winListNetworks();
}

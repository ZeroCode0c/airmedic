import { readFile } from 'fs/promises';
import { isIP } from 'net';
import { platform } from 'os';
import { run, runOrThrow } from './exec.js';
import { parseResolvConf, parseResolvectlDns, splitNmcli } from './parse.js';
import { getDefaultInterface } from './network.js';

const os = platform();

const STUBS = new Set(['127.0.0.53', '127.0.0.54', '::1']);

export async function getDnsServers(): Promise<string[]> {
  if (os === 'win32') {
    const out = await run('powershell', [
      '-NoProfile', '-NonInteractive', '-Command',
      "Get-DnsClientServerAddress -AddressFamily IPv4,IPv6 | Where-Object { $_.ServerAddresses } | ForEach-Object { $_.ServerAddresses }",
    ], 15_000);
    const list = out.split(/\r?\n/).map(s => s.trim()).filter(s => isIP(s) && !s.startsWith('fec0:'));
    if (list.length) return [...new Set(list)];
    const ipconfig = await run('ipconfig', ['/all']);
    const found = [...ipconfig.matchAll(/(\d{1,3}(?:\.\d{1,3}){3})/g)].map(m => m[1]);
    const lines = ipconfig.split(/\r?\n/);
    const dns: string[] = [];
    for (let i = 0; i < lines.length; i++) {
      if (/DNS/i.test(lines[i]) && /:\s*[\d.]+\s*$/.test(lines[i])) {
        dns.push(lines[i].split(':').pop()!.trim());
        for (let j = i + 1; j < lines.length && /^\s+[\d.]+\s*$/.test(lines[j]); j++) dns.push(lines[j].trim());
      }
    }
    return [...new Set(dns.filter(s => found.includes(s)))];
  }

  if (os === 'darwin') {
    const service = await macWifiService();
    const out = await run('networksetup', ['-getdnsservers', service]);
    const manual = out.split('\n').map(s => s.trim()).filter(s => isIP(s));
    if (manual.length) return manual;
    const scutil = await run('scutil', ['--dns']);
    const matches = [...scutil.matchAll(/nameserver\[\d+\]\s*:\s*(\S+)/g)].map(m => m[1]);
    return [...new Set(matches)];
  }

  // Linux: resolv.conf, unless it only points at the systemd-resolved stub.
  let servers: string[] = [];
  try {
    servers = parseResolvConf(await readFile('/etc/resolv.conf', 'utf-8'));
  } catch { /* missing */ }
  if (servers.length === 0 || servers.every(s => STUBS.has(s))) {
    const real = parseResolvectlDns(await run('resolvectl', ['dns'])).filter(s => isIP(s));
    if (real.length) return real;
  }
  return servers;
}

export function validateDnsServers(primary: unknown, secondary: unknown): string[] {
  const list = [primary, secondary].filter(v => v !== undefined && v !== null && v !== '');
  if (list.length === 0) throw new Error('dns.err.missing');
  for (const v of list) {
    if (typeof v !== 'string' || !isIP(v.trim())) throw new Error('dns.err.invalid');
  }
  return (list as string[]).map(s => s.trim());
}

async function macWifiService(): Promise<string> {
  const out = await run('networksetup', ['-listallhardwareports']);
  const m = out.match(/Hardware Port:\s*((?:Wi-Fi|AirPort)[^\n]*)/);
  return m?.[1]?.trim() ?? 'Wi-Fi';
}

async function linuxActiveConnection(): Promise<string> {
  const iface = await getDefaultInterface();
  if (iface) {
    const out = await run('nmcli', ['-g', 'GENERAL.CONNECTION', 'device', 'show', iface]);
    const name = splitNmcli(out).join(':');
    if (name) return name;
  }
  const out = await run('nmcli', ['-t', '-f', 'NAME,TYPE', 'connection', 'show', '--active']);
  const row = out.split('\n').map(splitNmcli).find(f => f[1] === '802-11-wireless' || f[1] === '802-3-ethernet');
  if (!row) throw new Error('dns.err.no_connection');
  return row[0];
}

async function winInterface(): Promise<string> {
  const out = await run('netsh', ['wlan', 'show', 'interfaces']);
  return out.match(/^\s*(?:Name|Nombre|Nom)\s*:\s*(.+)$/mi)?.[1]?.trim() || 'Wi-Fi';
}

/** Set static DNS servers on the active connection. */
export async function setDns(servers: string[]): Promise<void> {
  const v4 = servers.filter(s => isIP(s) === 4);
  const v6 = servers.filter(s => isIP(s) === 6);

  if (os === 'win32') {
    const name = await winInterface();
    for (const [family, list] of [['ip', v4], ['ipv6', v6]] as const) {
      if (!list.length) continue;
      await runOrThrow('netsh', ['interface', family, 'set', 'dns', `name=${name}`, 'static', list[0], 'primary']);
      for (let i = 1; i < list.length; i++) {
        await runOrThrow('netsh', ['interface', family, 'add', 'dns', `name=${name}`, list[i], `index=${i + 1}`]);
      }
    }
    return;
  }

  if (os === 'darwin') {
    await runOrThrow('networksetup', ['-setdnsservers', await macWifiService(), ...servers]);
    return;
  }

  const conn = await linuxActiveConnection();
  const args = ['connection', 'modify', 'id', conn];
  if (v4.length) args.push('ipv4.dns', v4.join(' '), 'ipv4.ignore-auto-dns', 'yes');
  if (v6.length) args.push('ipv6.dns', v6.join(' '), 'ipv6.ignore-auto-dns', 'yes');
  await runOrThrow('nmcli', args);
  await runOrThrow('nmcli', ['connection', 'up', 'id', conn]);
}

/** Go back to the DNS servers handed out by DHCP / the router. */
export async function resetDns(): Promise<void> {
  if (os === 'win32') {
    const name = await winInterface();
    await runOrThrow('netsh', ['interface', 'ip', 'set', 'dns', `name=${name}`, 'source=dhcp']);
    await run('netsh', ['interface', 'ipv6', 'set', 'dns', `name=${name}`, 'source=dhcp']);
    return;
  }
  if (os === 'darwin') {
    await runOrThrow('networksetup', ['-setdnsservers', await macWifiService(), 'Empty']);
    return;
  }
  const conn = await linuxActiveConnection();
  await runOrThrow('nmcli', [
    'connection', 'modify', 'id', conn,
    'ipv4.dns', '', 'ipv4.ignore-auto-dns', 'no',
    'ipv6.dns', '', 'ipv6.ignore-auto-dns', 'no',
  ]);
  await runOrThrow('nmcli', ['connection', 'up', 'id', conn]);
}

const KNOWN: Record<string, string> = {
  '1.1.1.1': 'Cloudflare',
  '1.0.0.1': 'Cloudflare (secondary)',
  '2606:4700:4700::1111': 'Cloudflare',
  '2606:4700:4700::1001': 'Cloudflare (secondary)',
  '8.8.8.8': 'Google',
  '8.8.4.4': 'Google (secondary)',
  '2001:4860:4860::8888': 'Google',
  '2001:4860:4860::8844': 'Google (secondary)',
  '9.9.9.9': 'Quad9',
  '149.112.112.112': 'Quad9 (secondary)',
  '208.67.222.222': 'OpenDNS',
  '208.67.220.220': 'OpenDNS (secondary)',
  '94.140.14.14': 'AdGuard',
  '94.140.15.15': 'AdGuard (secondary)',
  '100.100.100.100': 'Tailscale MagicDNS',
  'fd7a:115c:a1e0::53': 'Tailscale MagicDNS',
};

export function describeDns(server: string): string {
  return KNOWN[server] ?? '';
}

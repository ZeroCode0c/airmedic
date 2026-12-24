import chalk from 'chalk';
import { t } from '../i18n/index.js';
import { getWifiInfo, type WifiInfo } from '../utils/wifi.js';
import { NetworkMonitor, formatBytes } from '../utils/monitor.js';
import { colorSignal } from './format.js';
import { parsePositiveInt } from './monitor.js';

function colorValue(val: number, [lo, hi]: [number, number], higherIsBetter: boolean): string {
  const s = String(val);
  if (higherIsBetter) return val >= hi ? chalk.green(s) : val >= lo ? chalk.yellow(s) : chalk.red(s);
  return val <= lo ? chalk.green(s) : val <= hi ? chalk.yellow(s) : chalk.red(s);
}

export function sparkline(data: number[], width = 30): string {
  if (data.length === 0) return chalk.dim('░'.repeat(width));
  const recent = data.slice(-width);
  const max = Math.max(...recent, 1);
  const blocks = ['▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'];
  return recent.map(v => chalk.cyan(blocks[Math.min(Math.floor((v / max) * 7), 7)])).join('');
}

export async function watchCommand(options: { interval?: string }): Promise<void> {
  let interval: number;
  try {
    interval = parsePositiveInt(options.interval, 2, 1, 3600);
  } catch {
    console.error(chalk.red(`  ${t('monitor.bad_interval', { value: String(options.interval) })}`));
    process.exitCode = 2;
    return;
  }
  const monitor = new NetworkMonitor(interval);
  const dl: number[] = [], ul: number[] = [], lat: number[] = [];
  let peakDl = 0, peakUl = 0;
  let wifi: WifiInfo | null = null;
  let wifiAt = 0;
  const tty = process.stdout.isTTY;

  const refreshWifi = async () => {
    // Wi-Fi details change slowly and are expensive to read: refresh every 10 s.
    if (Date.now() - wifiAt < 10_000) return;
    wifiAt = Date.now();
    wifi = await getWifiInfo().catch(() => null);
  };

  if (tty) process.stdout.write('\x1b[?25l\x1b[2J\x1b[H');
  process.stdout.write(chalk.dim(`  ${t('watch.starting')}\n`));

  monitor.onData((store, { bw, lat: l }) => {
    dl.push(bw.downloadMbps);
    ul.push(bw.uploadMbps);
    if (l.ms >= 0) lat.push(l.ms);
    for (const a of [dl, ul, lat]) if (a.length > 120) a.shift();
    peakDl = Math.max(peakDl, bw.downloadMbps);
    peakUl = Math.max(peakUl, bw.uploadMbps);

    const L = {
      net: t('common.network'), sig: t('signal.signal'), ch: t('common.channel'), dl: t('common.download'),
      ul: t('common.upload'), lat: t('common.latency'), rx: t('watch.total_rx'), tx: t('watch.total_tx'),
    };
    const w = Math.max(...Object.values(L).map(s => s.length)) + 2;
    const lab = (s: string) => chalk.dim(s.padEnd(w));
    const lines: string[] = ['', `  ${chalk.bold.cyan('airmedic watch')} ${chalk.dim(`— ${t('watch.subtitle')}`)}`, `  ${chalk.dim('─'.repeat(50))}`, ''];
    const wi = wifi as WifiInfo | null;
    if (wi?.ssid) {
      lines.push(`  ${lab(L.net)}${chalk.bold(wi.ssid)}`);
      lines.push(`  ${lab(L.sig)}${colorSignal(wi.signal)}`);
      if (wi.channel) lines.push(`  ${lab(L.ch)}${wi.channel}${wi.band ? chalk.dim(` (${wi.band} GHz)`) : ''}`);
      lines.push('');
    }
    const peak = chalk.dim(t('watch.peak'));
    lines.push(`  ${lab(L.dl)}${colorValue(bw.downloadMbps, [10, 50], true)} ${chalk.dim('Mbps')}  ${peak} ${peakDl} Mbps`);
    lines.push(`  ${lab('')}${sparkline(dl)}`, '');
    lines.push(`  ${lab(L.ul)}${colorValue(bw.uploadMbps, [5, 20], true)} ${chalk.dim('Mbps')}  ${peak} ${peakUl} Mbps`);
    lines.push(`  ${lab('')}${sparkline(ul)}`, '');
    lines.push(`  ${lab(L.lat)}${l.ms >= 0 ? colorValue(l.ms, [30, 80], false) + chalk.dim(' ms') : chalk.red(t('common.timeout'))}`);
    lines.push(`  ${lab('')}${sparkline(lat)}`, '');
    lines.push(`  ${lab(L.rx)}${formatBytes(store.totalRx)}`);
    lines.push(`  ${lab(L.tx)}${formatBytes(store.totalTx)}`, '');
    lines.push(`  ${chalk.dim('─'.repeat(50))}`);
    lines.push(chalk.dim(`  ${t('watch.footer', { time: new Date().toLocaleTimeString(), n: interval })}`), '');
    // Redraw in place (no full clear: avoids flicker).
    if (tty) process.stdout.write('\x1b[H' + lines.map(s => s + '\x1b[K').join('\n') + '\x1b[J');
    else process.stdout.write(lines.join('\n') + '\n');
    void refreshWifi();
  });

  await refreshWifi();
  await monitor.start();

  const stop = () => {
    monitor.stop();
    if (tty) process.stdout.write('\x1b[?25h\x1b[2J\x1b[H');
    process.stdout.write(chalk.dim(`  ${t('watch.stopped')}\n\n`));
    process.exit(0);
  };
  process.on('SIGINT', stop);
  process.on('SIGTERM', stop);
}

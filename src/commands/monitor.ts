import { join, dirname } from 'path';
import { fileURLToPath } from 'url';
import { randomBytes } from 'crypto';
import { execFile } from 'child_process';
import chalk from 'chalk';
import ora from 'ora';
import { t } from '../i18n/index.js';
import { NetworkMonitor } from '../utils/monitor.js';
import { getDnsServers, setDns, resetDns, describeDns } from '../utils/dns.js';
import { getLocalIP, getGateway } from '../utils/network.js';
import { listSavedNetworks, getPassword, getNetworkSecurity } from '../utils/wifi.js';
import { scanNetwork } from '../utils/scanner.js';
import { dataDir, loadHistory, saveHistory, loadAlerts, saveAlerts } from '../utils/store.js';
import { checkAlerts, getAlertLog } from '../utils/alerts.js';
import { createDashboardServer, isLoopback } from '../server.js';
import { errorText } from './format.js';

const WEB_DIST = join(dirname(fileURLToPath(import.meta.url)), '..', '..', 'web', 'dist');

export interface MonitorOptions {
  port?: string;
  interval?: string;
  host?: string;
  open?: boolean;
}

export function parsePositiveInt(value: string | undefined, fallback: number, min: number, max: number): number {
  if (value === undefined) return fallback;
  const n = Number(value);
  if (!Number.isInteger(n) || n < min || n > max) throw new RangeError(String(value));
  return n;
}

function openBrowser(url: string): void {
  const ignore = () => {};
  if (process.platform === 'darwin') execFile('open', [url], ignore);
  else if (process.platform === 'win32') execFile('rundll32', ['url.dll,FileProtocolHandler', url], ignore);
  else execFile('xdg-open', [url], ignore);
}

export async function monitorCommand(options: MonitorOptions): Promise<void> {
  let port: number, interval: number;
  try {
    port = parsePositiveInt(options.port, 3142, 1, 65535);
  } catch {
    console.error(chalk.red(`  ${t('monitor.bad_port', { value: String(options.port) })}`));
    process.exitCode = 2;
    return;
  }
  try {
    interval = parsePositiveInt(options.interval, 5, 1, 3600);
  } catch {
    console.error(chalk.red(`  ${t('monitor.bad_interval', { value: String(options.interval) })}`));
    process.exitCode = 2;
    return;
  }
  const host = options.host || '127.0.0.1';
  const spinner = ora(t('monitor.starting')).start();

  const [history, alerts] = await Promise.all([loadHistory(), loadAlerts()]);
  const monitor = new NetworkMonitor(interval);
  Object.assign(monitor.store, {
    bandwidth: history.bandwidth, latency: history.latency, totalRx: history.totalRx, totalTx: history.totalTx,
  });

  monitor.onData((_store, { bw, lat }) => {
    checkAlerts(alerts, bw, lat);
  });

  const token = process.env.AIRMEDIC_TOKEN || randomBytes(24).toString('hex');
  const server = createDashboardServer({
    monitor, alerts, token, host, port, webDist: WEB_DIST,
    deps: {
      listSavedNetworks, getPassword, getNetworkSecurity, getDnsServers, setDns, resetDns, describeDns,
      scanNetwork, getLocalIP, getGateway, getAlertLog, saveAlerts,
    },
  });

  const persist = () => saveHistory(monitor.store).catch(err => {
    console.error(chalk.yellow(`  ${t('monitor.save_failed', { error: errorText(err) })}`));
  });
  const saveTimer = setInterval(persist, 60_000);

  server.on('error', (err: NodeJS.ErrnoException) => {
    spinner.fail(err.code === 'EADDRINUSE' ? t('monitor.port_in_use', { port }) : errorText(err));
    monitor.stop();
    clearInterval(saveTimer);
    process.exitCode = 1;
  });

  await monitor.start();
  void monitor.sample();

  server.listen(port, host, () => {
    spinner.stop();
    const shown = host.includes(':') ? `[${host}]` : host === '0.0.0.0' ? '127.0.0.1' : host;
    const base = `http://${shown}:${port}`;
    const link = `${base}/auth?token=${token}`;
    const L = [t('monitor.dashboard'), 'API', t('monitor.interval'), t('monitor.storage')];
    const w = Math.max(...L.map(l => l.length)) + 2;
    console.log();
    console.log(`  ${chalk.bold.cyan('airmedic monitor')} ${chalk.dim(`— ${t('monitor.subtitle')}`)}`);
    console.log();
    console.log(`  ${chalk.dim(L[0].padEnd(w))}${chalk.bold(link)}`);
    console.log(`  ${chalk.dim(L[1].padEnd(w))}${base}/api/status ${chalk.dim(`(Authorization: Bearer ${token})`)}`);
    console.log(`  ${chalk.dim(L[2].padEnd(w))}${t('monitor.every', { n: interval })}`);
    console.log(`  ${chalk.dim(L[3].padEnd(w))}${join(dataDir(), 'history.json')}`);
    if (!isLoopback(host)) {
      console.log();
      console.log(chalk.yellow(`  ⚠ ${t('monitor.exposed', { host })}`));
    }
    console.log();
    console.log(chalk.dim(`  ${t('common.ctrl_c')}`));
    console.log();
    if (options.open !== false) openBrowser(link);
  });

  let stopping = false;
  const shutdown = async () => {
    if (stopping) return;
    stopping = true;
    console.log(chalk.dim(`\n  ${t('monitor.stopping')}`));
    monitor.stop();
    clearInterval(saveTimer);
    await persist();
    server.closeAllConnections?.();
    server.close(() => process.exit(0));
    setTimeout(() => process.exit(0), 2000).unref();
  };
  process.on('SIGINT', shutdown);
  process.on('SIGTERM', shutdown);
}

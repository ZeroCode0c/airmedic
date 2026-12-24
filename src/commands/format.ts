import chalk from 'chalk';
import { t } from '../i18n/index.js';
import { signalQuality } from '../utils/wifi.js';

export const LINE = chalk.dim('─'.repeat(48));

/** Label column wide enough for the longest translated label of a screen. */
export function makeRow(labels: string[]) {
  const width = Math.max(...labels.map(l => l.length)) + 2;
  return (label: string, value: string) => console.log(`  ${chalk.dim(label.padEnd(width))} ${value}`);
}

export function qualityLabel(dbm: number | null): string {
  return t(`signal.q.${signalQuality(dbm)}`);
}

export function colorSignal(dbm: number | null): string {
  if (dbm === null || dbm >= 0) return chalk.dim(t('common.unknown'));
  const text = `${dbm} dBm (${qualityLabel(dbm)})`;
  if (dbm >= -60) return chalk.green(text);
  if (dbm >= -70) return chalk.yellow(text);
  return chalk.red(text);
}

export function colorLatency(ms: number): string {
  if (ms < 0) return chalk.red(t('common.timeout'));
  if (ms <= 30) return chalk.green(`${ms} ms`);
  if (ms <= 80) return chalk.yellow(`${ms} ms`);
  return chalk.red(`${ms} ms`);
}

export function colorSpeed(mbps: number): string {
  if (mbps <= 0) return chalk.red(t('common.failed'));
  if (mbps >= 100) return chalk.green(`${mbps} Mbps`);
  if (mbps >= 25) return chalk.yellow(`${mbps} Mbps`);
  return chalk.red(`${mbps} Mbps`);
}

export function maskPassword(password: string): string {
  if (password.length <= 4) return '****';
  return password.slice(0, 2) + '*'.repeat(password.length - 4) + password.slice(-2);
}

/** Error messages that are catalog keys get translated; others are shown as is. */
export function errorText(err: unknown): string {
  const msg = err instanceof Error ? err.message : String(err);
  const key = /^[a-z_]+(\.[a-z_]+)+$/.test(msg) ? t(msg) : msg;
  return key;
}

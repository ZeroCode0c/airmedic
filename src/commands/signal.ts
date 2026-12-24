import chalk from 'chalk';
import ora from 'ora';
import { t } from '../i18n/index.js';
import { getWifiInfo } from '../utils/wifi.js';
import { errorText, makeRow, qualityLabel } from './format.js';

export function signalBar(dbm: number | null): string {
  if (dbm === null) return chalk.dim('░'.repeat(5) + ' ' + t('common.unknown'));
  const filled = dbm >= -50 ? 5 : dbm >= -60 ? 4 : dbm >= -67 ? 3 : dbm >= -75 ? 2 : dbm >= -85 ? 1 : 0;
  const color = filled >= 4 ? chalk.green : filled >= 3 ? chalk.yellow : chalk.red;
  return `${color('█'.repeat(filled))}${chalk.dim('░'.repeat(5 - filled))} ${color(qualityLabel(dbm))}`;
}

export async function signalCommand(): Promise<void> {
  const spinner = ora(t('signal.measuring')).start();
  try {
    const info = await getWifiInfo();
    if (!info.ssid) {
      spinner.fail(t('common.not_connected'));
      process.exitCode = 1;
      return;
    }
    spinner.stop();
    const L = {
      net: t('common.network'), sig: t('signal.signal'), q: t('signal.quality'),
      ch: t('common.channel'), band: t('common.band'), bssid: 'BSSID', radio: t('common.radio'),
    };
    const row = makeRow(Object.values(L));
    console.log();
    row(L.net, chalk.bold(info.ssid));
    row(L.sig, info.signal === null ? chalk.dim(t('common.unknown')) : `${info.signal} dBm`);
    row(L.q, signalBar(info.signal));
    if (info.channel) row(L.ch, String(info.channel));
    if (info.band) row(L.band, `${info.band} GHz`);
    if (info.bssid) row(L.bssid, info.bssid);
    if (info.radioType) row(L.radio, info.radioType);
    console.log();
  } catch (err) {
    spinner.fail(t('signal.failed'));
    console.log(chalk.dim(`  ${errorText(err)}`));
    process.exitCode = 1;
  }
}

import chalk from 'chalk';
import ora from 'ora';
import qrcode from 'qrcode-terminal';
import { t } from '../i18n/index.js';
import { getWifiInfo, getPassword, getNetworkSecurity } from '../utils/wifi.js';
import { wifiQrPayload } from '../utils/parse.js';
import { errorText } from './format.js';

export async function qrCommand(networkName: string | undefined): Promise<void> {
  const spinner = ora(t('qr.generating')).start();
  try {
    const info = networkName ? null : await getWifiInfo();
    const ssid = networkName || info?.ssid || '';
    if (!ssid) {
      spinner.fail(t('common.not_connected'));
      process.exitCode = 1;
      return;
    }
    const [password, savedSecurity] = await Promise.all([
      getPassword(ssid),
      info ? Promise.resolve('') : getNetworkSecurity(ssid),
    ]);
    const security = info?.security || savedSecurity;
    // An empty password on a protected network means we could not read it, not an open network.
    if (!password && security && !/^(open|none|--)$/i.test(security)) {
      spinner.fail(t('pass.not_found', { ssid: chalk.bold(ssid) }));
      console.log(chalk.dim(`  ${t('pass.privileges')}`));
      process.exitCode = 1;
      return;
    }
    const payload = wifiQrPayload(ssid, password, security);
    spinner.stop();
    console.log();
    console.log(`  ${chalk.dim(t('common.network'))} ${chalk.bold(ssid)}`);
    console.log(`  ${chalk.dim(t('qr.scan'))}`);
    console.log();
    qrcode.generate(payload, { small: true }, (qr: string) => {
      for (const line of qr.split('\n')) console.log(`  ${line}`);
      console.log();
    });
  } catch (err) {
    spinner.fail(t('qr.failed'));
    console.log(chalk.dim(`  ${errorText(err)}`));
    process.exitCode = 1;
  }
}

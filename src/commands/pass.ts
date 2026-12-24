import chalk from 'chalk';
import ora from 'ora';
import { t } from '../i18n/index.js';
import { getSSID, getPassword } from '../utils/wifi.js';
import { errorText } from './format.js';

export async function passCommand(networkName: string | undefined, options: { copy?: boolean }): Promise<void> {
  const spinner = ora(t('pass.fetching')).start();
  try {
    const ssid = networkName || await getSSID();
    if (!ssid) {
      spinner.fail(t('common.not_connected'));
      console.log(chalk.dim(`  ${t('pass.tip')}`));
      process.exitCode = 1;
      return;
    }
    spinner.text = t('pass.fetching_for', { ssid });
    const password = await getPassword(ssid);
    if (!password) {
      spinner.fail(t('pass.not_found', { ssid: chalk.bold(ssid) }));
      console.log(chalk.dim(`  ${t('pass.privileges')}`));
      process.exitCode = 1;
      return;
    }
    spinner.stop();
    const w = Math.max(t('common.network').length, t('common.password').length) + 2;
    console.log();
    console.log(`  ${chalk.dim(t('common.network').padEnd(w))}${chalk.bold(ssid)}`);
    console.log(`  ${chalk.dim(t('common.password').padEnd(w))}${chalk.green.bold(password)}`);
    if (options.copy) {
      const { default: clipboardy } = await import('clipboardy');
      try {
        await clipboardy.write(password);
        console.log();
        console.log(`  ${chalk.dim(t('pass.copied'))} ${chalk.green('✓')}`);
      } catch {
        console.log();
        console.log(chalk.yellow(`  ${t('pass.copy_failed')}`));
      }
    }
    console.log();
  } catch (err) {
    spinner.fail(t('pass.failed'));
    console.log(chalk.dim(`  ${errorText(err)}`));
    process.exitCode = 1;
  }
}

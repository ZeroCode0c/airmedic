import chalk from 'chalk';
import ora from 'ora';
import { t } from '../i18n/index.js';
import { listSavedNetworks } from '../utils/wifi.js';
import { errorText } from './format.js';

export async function listCommand(): Promise<void> {
  const spinner = ora(t('list.loading')).start();
  try {
    const networks = await listSavedNetworks();
    if (networks.length === 0) {
      spinner.warn(t('list.none'));
      return;
    }
    spinner.stop();
    console.log();
    console.log(`  ${chalk.bold(t('list.title'))} ${chalk.dim(`(${t('list.count', { n: networks.length })})`)}`);
    console.log();
    const pad = String(networks.length).length;
    networks.forEach((n, i) => console.log(`  ${chalk.dim(`${String(i + 1).padStart(pad)}.`)} ${n.name}`));
    console.log();
  } catch (err) {
    spinner.fail(t('list.failed'));
    console.log(chalk.dim(`  ${errorText(err)}`));
    process.exitCode = 1;
  }
}

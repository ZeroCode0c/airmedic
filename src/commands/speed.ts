import chalk from 'chalk';
import ora from 'ora';
import { t } from '../i18n/index.js';
import { runSpeedTest } from '../utils/speedtest.js';
import { colorLatency, colorSpeed, errorText, makeRow } from './format.js';

export async function speedCommand(): Promise<void> {
  console.log();
  const spinner = ora(t('speed.latency')).start();
  try {
    const r = await runSpeedTest(phase => {
      spinner.text = t(`speed.${phase}`);
    });
    spinner.stop();
    const L = { lat: t('common.latency'), dl: t('common.download'), ul: t('common.upload') };
    const row = makeRow(Object.values(L));
    console.log(`  ${chalk.bold(t('speed.title'))}`);
    console.log();
    row(L.lat, colorLatency(r.latency));
    row(L.dl, chalk.bold(colorSpeed(r.download)));
    row(L.ul, chalk.bold(colorSpeed(r.upload)));
    console.log();
    console.log(chalk.dim(`  ${t('speed.powered')}`));
    console.log();
  } catch (err) {
    spinner.fail(t('speed.failed'));
    console.log(chalk.dim(`  ${errorText(err)}`));
    console.log();
    process.exitCode = 1;
  }
}

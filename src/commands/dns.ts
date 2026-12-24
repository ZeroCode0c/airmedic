import chalk from 'chalk';
import ora from 'ora';
import { t } from '../i18n/index.js';
import { getDnsServers, setDns, resetDns, describeDns, validateDnsServers } from '../utils/dns.js';
import { errorText } from './format.js';

function printServers(servers: string[]): void {
  for (const s of servers) {
    const provider = describeDns(s);
    console.log(`  ${chalk.cyan('●')} ${s}${provider ? chalk.dim(` (${provider})`) : ''}`);
  }
}

export async function dnsCommand(): Promise<void> {
  const spinner = ora(t('dns.reading')).start();
  try {
    const servers = await getDnsServers();
    if (servers.length === 0) {
      spinner.warn(t('dns.not_detected'));
      return;
    }
    spinner.stop();
    console.log();
    console.log(`  ${chalk.bold(t('dns.title'))}`);
    console.log();
    printServers(servers);
    console.log();
  } catch (err) {
    spinner.fail(t('dns.read_failed'));
    console.log(chalk.dim(`  ${errorText(err)}`));
    process.exitCode = 1;
  }
}

async function apply(servers: string[]): Promise<void> {
  const spinner = ora(t('dns.setting', { servers: servers.join(', ') })).start();
  try {
    await setDns(servers);
    spinner.succeed(t('dns.updated'));
    console.log();
    printServers(servers);
    console.log();
    console.log(chalk.dim(`  ${t('dns.restart_hint')}`));
    console.log(chalk.dim(`  ${t('dns.reset_hint')}`));
    console.log();
  } catch (err) {
    spinner.fail(t('dns.update_failed'));
    console.log(chalk.dim(`  ${t('common.needs_admin')}`));
    console.log(chalk.dim(`  ${errorText(err)}`));
    console.log();
    process.exitCode = 1;
  }
}

export async function dnsSetCommand(primary: string, secondary?: string): Promise<void> {
  let servers: string[];
  try {
    servers = validateDnsServers(primary, secondary);
  } catch (err) {
    console.error(chalk.red(`  ${errorText(err)}`));
    process.exitCode = 2;
    return;
  }
  await apply(servers);
}

export async function dnsFixCommand(): Promise<void> {
  await apply(['1.1.1.1', '1.0.0.1']);
}

export async function dnsResetCommand(): Promise<void> {
  const spinner = ora(t('dns.resetting')).start();
  try {
    await resetDns();
    spinner.succeed(t('dns.reset_done'));
  } catch (err) {
    spinner.fail(t('dns.update_failed'));
    console.log(chalk.dim(`  ${t('common.needs_admin')}`));
    console.log(chalk.dim(`  ${errorText(err)}`));
    process.exitCode = 1;
  }
}

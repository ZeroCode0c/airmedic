#!/usr/bin/env node

import { readFileSync } from 'fs';
import { Command } from 'commander';
import { t, resolve, setLanguage, firstRunPrompt } from './i18n/index.js';
import { passCommand } from './commands/pass.js';
import { qrCommand } from './commands/qr.js';
import { listCommand } from './commands/list.js';
import { signalCommand } from './commands/signal.js';
import { speedCommand } from './commands/speed.js';
import { dnsCommand, dnsFixCommand, dnsSetCommand, dnsResetCommand } from './commands/dns.js';
import { doctorCommand } from './commands/doctor.js';
import { monitorCommand } from './commands/monitor.js';
import { watchCommand } from './commands/watch.js';
import { langCommand } from './commands/lang.js';

const pkg = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf-8')) as { version: string };

// --no-lang-prompt is accepted anywhere on the command line.
const argv = process.argv.filter(a => a !== '--no-lang-prompt');
const noPrompt = argv.length !== process.argv.length;
const userArgs = argv.slice(2);

setLanguage(resolve().code);
const skipPrompt = noPrompt || userArgs.length === 0 || userArgs[0] === 'lang' ||
  userArgs.some(a => ['-h', '--help', '-V', '--version', '--json'].includes(a));
if (!skipPrompt) await firstRunPrompt();

const program = new Command();

program
  .name('airmedic')
  .description(t('cli.description'))
  .version(pkg.version, '-V, --version', t('cli.version'))
  .helpOption('-h, --help', t('cli.help'))
  .addHelpCommand(false)
  .addHelpText('after', `\n${t('cli.help_footer')}`);

program.command('pass')
  .description(t('cli.pass'))
  .argument('[network]', t('cli.arg.network'))
  .option('-c, --copy', t('cli.opt.copy'))
  .action(passCommand);

program.command('qr')
  .description(t('cli.qr'))
  .argument('[network]', t('cli.arg.network'))
  .action(qrCommand);

program.command('list').description(t('cli.list')).action(listCommand);
program.command('signal').description(t('cli.signal')).action(signalCommand);
program.command('speed').description(t('cli.speed')).action(speedCommand);

const dns = program.command('dns').description(t('cli.dns'));
dns.command('show', { isDefault: true }).description(t('cli.dns.show')).action(dnsCommand);
dns.command('set')
  .description(t('cli.dns.set'))
  .argument('<primary>', t('cli.arg.primary'))
  .argument('[secondary]', t('cli.arg.secondary'))
  .action(dnsSetCommand);
dns.command('fix').description(t('cli.dns.fix')).action(dnsFixCommand);
dns.command('reset').description(t('cli.dns.reset')).action(dnsResetCommand);

program.command('doctor')
  .description(t('cli.doctor'))
  .option('--no-speed', t('cli.opt.no_speed'))
  .option('--json', t('cli.opt.json'))
  .action(doctorCommand);

for (const name of ['monitor', 'ui']) {
  program.command(name)
    .description(name === 'ui' ? t('cli.ui') : t('cli.monitor'))
    .option('-p, --port <port>', t('cli.opt.port'), '3142')
    .option('-i, --interval <seconds>', t('cli.opt.interval'), '5')
    .option('--host <address>', t('cli.opt.host'), '127.0.0.1')
    .option('--no-open', t('cli.opt.no_open'))
    .action(monitorCommand);
}

program.command('watch')
  .description(t('cli.watch'))
  .option('-i, --interval <seconds>', t('cli.opt.watch_interval'), '2')
  .action(watchCommand);

program.command('lang')
  .description(t('cli.lang'))
  .argument('[code]', t('cli.arg.lang'))
  .option('--reset', t('cli.opt.reset'))
  .action(langCommand);

await program.parseAsync(argv);

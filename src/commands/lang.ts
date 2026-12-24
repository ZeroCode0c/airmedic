import chalk from 'chalk';
import { t, available, languageName, match, resolve, saveLanguage, resetLanguage, setLanguage, configFile } from '../i18n/index.js';

export function langCommand(code: string | undefined, options: { reset?: boolean }): void {
  if (options.reset) {
    resetLanguage();
    const r = resolve();
    setLanguage(r.code);
    console.log(t('lang.reset_done'));
    if (process.env.AIRMEDIC_LANG) console.log(chalk.yellow(t('lang.env_wins', { value: process.env.AIRMEDIC_LANG })));
    return;
  }
  if (code) {
    const m = match(code);
    if (!m) {
      console.error(chalk.red(t('lang.unknown', { code, list: available().join(', ') })));
      process.exitCode = 2;
      return;
    }
    saveLanguage(m);
    setLanguage(m);
    console.log(t('lang.saved', { name: languageName(m), file: configFile() }));
    if (process.env.AIRMEDIC_LANG && match(process.env.AIRMEDIC_LANG) !== m) {
      console.log(chalk.yellow(t('lang.env_wins', { value: process.env.AIRMEDIC_LANG })));
    }
    return;
  }
  const r = resolve();
  console.log(t('lang.current', { name: languageName(r.code), code: r.code, origin: t(`lang.origin.${r.origin}`) }));
  console.log(chalk.dim(t('lang.available', { list: available().map(c => `${c} (${languageName(c)})`).join(', ') })));
}

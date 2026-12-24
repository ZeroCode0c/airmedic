import chalk from 'chalk';
import ora from 'ora';
import { t } from '../i18n/index.js';
import { getWifiInfo, getPassword, signalQuality, estimateCongestion } from '../utils/wifi.js';
import { getLatency, getLocalIP, getGateway } from '../utils/network.js';
import { getDnsServers, describeDns } from '../utils/dns.js';
import { runSpeedTest, type SpeedResult } from '../utils/speedtest.js';
import { LINE, colorLatency, colorSignal, colorSpeed, errorText, makeRow, maskPassword } from './format.js';

export interface DoctorReport {
  wifi: Awaited<ReturnType<typeof getWifiInfo>>;
  quality: string;
  congestion: ReturnType<typeof estimateCongestion>;
  hasPassword: boolean;
  localIP: string;
  gateway: string;
  latencyMs: number;
  gatewayLatencyMs: number;
  dns: { address: string; provider: string }[];
  speed: SpeedResult | null;
  warnings: string[];
}

/** Warning codes; the CLI translates them as `doctor.w.<code>`. */
export function diagnose(r: Omit<DoctorReport, 'warnings'>): string[] {
  const w: string[] = [];
  if (r.wifi.signal !== null && r.wifi.signal < -75) w.push('weak_signal');
  if (r.wifi.signal === null) w.push('signal_unknown');
  if (r.gatewayLatencyMs > 50) w.push('slow_gateway');
  if (r.latencyMs < 0) w.push('ping_failed');
  else if (r.latencyMs > 100) w.push('high_latency');
  if (r.speed && r.speed.download > 0 && r.speed.download < 10) w.push('slow_download');
  if (r.speed && r.speed.download === 0 && r.speed.upload === 0) w.push('speed_failed');
  if (r.congestion.level === 'high') w.push('congested');
  if (r.wifi.band === '2.4') w.push('band_24');
  if (r.dns.length === 0) w.push('no_dns');
  if (!r.gateway) w.push('no_gateway');
  return w;
}

export async function doctorCommand(options: { speed?: boolean; json?: boolean }): Promise<void> {
  const quiet = Boolean(options.json);
  if (!quiet) {
    console.log();
    console.log(`  ${chalk.bold.cyan('airmedic doctor')} ${chalk.dim(`— ${t('doctor.subtitle')}`)}`);
    console.log(`  ${LINE}`);
    console.log();
  }
  const spinner = ora({ text: t('doctor.checking_wifi'), isSilent: quiet }).start();

  try {
    const wifi = await getWifiInfo();
    if (!wifi.ssid) {
      spinner.fail(t('common.not_connected'));
      if (quiet) console.log(JSON.stringify({ error: 'not_connected' }));
      process.exitCode = 1;
      return;
    }

    spinner.text = t('doctor.checking_password');
    const password = await getPassword(wifi.ssid).catch(() => '');

    spinner.text = t('doctor.checking_network');
    const [latencyMs, localIP, gateway, dnsServers] = await Promise.all([
      getLatency(), getLocalIP(), getGateway(), getDnsServers(),
    ]);
    const gatewayLatencyMs = gateway ? await getLatency(gateway) : -1;

    let speed: SpeedResult | null = null;
    if (options.speed !== false) {
      try {
        speed = await runSpeedTest(phase => { spinner.text = t(`speed.${phase}`); });
      } catch {
        speed = { download: 0, upload: 0, latency: -1 };
      }
    }
    spinner.stop();

    const base = {
      wifi,
      quality: signalQuality(wifi.signal),
      congestion: estimateCongestion(wifi.channel, wifi.band, wifi.neighborChannels),
      hasPassword: Boolean(password),
      localIP, gateway, latencyMs, gatewayLatencyMs,
      dns: dnsServers.map(s => ({ address: s, provider: describeDns(s) })),
      speed,
    };
    const report: DoctorReport = { ...base, warnings: diagnose(base) };

    if (quiet) {
      console.log(JSON.stringify(report, null, 2));
      return;
    }

    const L = {
      net: t('common.network'), pw: t('common.password'), sec: t('common.security'), bssid: 'BSSID',
      radio: t('common.radio'), str: t('doctor.strength'), ch: t('common.channel'), band: t('common.band'),
      cong: t('doctor.congestion'), ip: t('doctor.local_ip'), gw: t('doctor.gateway'), lat: t('common.latency'),
      gwlat: t('doctor.gateway_latency'), dl: t('common.download'), ul: t('common.upload'), dns: t('doctor.server'),
    };
    const row = makeRow(Object.values(L));

    console.log(`  ${chalk.bold(t('doctor.section.connection'))}`);
    row(L.net, chalk.bold(wifi.ssid));
    if (password) row(L.pw, chalk.dim(maskPassword(password)));
    row(L.sec, wifi.security || chalk.dim(t('common.unknown')));
    if (wifi.bssid) row(L.bssid, wifi.bssid);
    if (wifi.radioType) row(L.radio, wifi.radioType);
    console.log();

    console.log(`  ${chalk.bold(t('doctor.section.signal'))}`);
    row(L.str, colorSignal(wifi.signal));
    if (wifi.channel) row(L.ch, String(wifi.channel));
    if (wifi.band) row(L.band, `${wifi.band} GHz`);
    if (report.congestion.level !== 'unknown') {
      const text = t(`doctor.cong.${report.congestion.level}`, { n: report.congestion.count });
      row(L.cong, report.congestion.level === 'low' ? chalk.green(text) : chalk.yellow(text));
    }
    console.log();

    console.log(`  ${chalk.bold(t('doctor.section.network'))}`);
    if (localIP) row(L.ip, localIP);
    if (gateway) row(L.gw, gateway);
    if (gateway) row(L.gwlat, colorLatency(gatewayLatencyMs));
    row(L.lat, colorLatency(latencyMs));
    console.log();

    if (speed) {
      console.log(`  ${chalk.bold(t('doctor.section.speed'))}`);
      row(L.dl, colorSpeed(speed.download));
      row(L.ul, colorSpeed(speed.upload));
      console.log();
    }

    console.log(`  ${chalk.bold('DNS')}`);
    if (report.dns.length) {
      for (const d of report.dns) row(L.dns, d.provider ? `${d.address} ${chalk.dim(`(${d.provider})`)}` : d.address);
    } else {
      row(L.dns, chalk.dim(t('dns.not_detected')));
    }
    console.log();

    if (report.warnings.length) {
      console.log(`  ${chalk.bold.yellow(t('doctor.warnings'))}`);
      for (const w of report.warnings) console.log(`  ${chalk.yellow('⚠')} ${t(`doctor.w.${w}`)}`);
    } else {
      console.log(`  ${chalk.green('✓')} ${chalk.dim(t('doctor.no_issues'))}`);
    }
    console.log();
    console.log(`  ${LINE}`);
    console.log();
  } catch (err) {
    spinner.fail(t('doctor.failed'));
    console.log(chalk.dim(`  ${errorText(err)}`));
    process.exitCode = 1;
  }
}

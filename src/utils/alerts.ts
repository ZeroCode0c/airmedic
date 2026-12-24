import { execFile } from 'child_process';
import { platform } from 'os';
import type { AlertRule, AlertsConfig } from './store.js';
import type { BandwidthPoint, LatencyPoint } from './monitor.js';

const os = platform();
const COOLDOWN_MS = 5 * 60 * 1000; // between two firings of the same rule
const MAX_ALERT_LOG = 100;

export interface AlertEvent {
  rule: AlertRule;
  value: number;
  message: string;
  timestamp: number;
}

const recentAlerts: AlertEvent[] = [];

/** Newest first. */
export function getAlertLog(): AlertEvent[] {
  return recentAlerts;
}

const UNITS = { latency: 'ms', download: 'Mbps', upload: 'Mbps' } as const;

export function evaluateRule(rule: AlertRule, bw: BandwidthPoint, lat: LatencyPoint): number | null {
  const value = rule.metric === 'latency' ? lat.ms : rule.metric === 'download' ? bw.downloadMbps : bw.uploadMbps;
  if (rule.metric === 'latency' && value < 0) return null; // a timeout is not a latency value
  const hit = rule.condition === 'above' ? value > rule.threshold : value < rule.threshold;
  return hit ? value : null;
}

export function checkAlerts(
  config: AlertsConfig,
  bw: BandwidthPoint,
  lat: LatencyPoint,
  now = Date.now(),
  notify = true,
): AlertEvent[] {
  const fired: AlertEvent[] = [];
  for (const rule of config.rules) {
    if (!rule.enabled) continue;
    if (rule.lastTriggered && now - rule.lastTriggered < COOLDOWN_MS) continue;
    const value = evaluateRule(rule, bw, lat);
    if (value === null) continue;
    const unit = UNITS[rule.metric];
    const event: AlertEvent = {
      rule: { ...rule },
      value,
      message: `${rule.metric} is ${value}${unit} (${rule.condition} ${rule.threshold}${unit})`,
      timestamp: now,
    };
    rule.lastTriggered = now;
    fired.push(event);
    recentAlerts.unshift(event);
    if (recentAlerts.length > MAX_ALERT_LOG) recentAlerts.length = MAX_ALERT_LOG;
    if (notify && config.desktopNotifications) sendDesktopNotification(event.message);
    if (notify && rule.webhookUrl) void sendWebhook(rule.webhookUrl, event);
  }
  return fired;
}

/** No shell: the message is passed as an argument, never interpolated into a command line. */
function sendDesktopNotification(msg: string): void {
  const title = 'airmedic';
  const ignore = () => {};
  try {
    if (os === 'darwin') {
      execFile('osascript', [
        '-e', 'on run argv', '-e', 'display notification (item 1 of argv) with title (item 2 of argv)', '-e', 'end run',
        msg, title,
      ], ignore);
    } else if (os === 'win32') {
      const script = `$m=$env:AIRMEDIC_NOTIFY;[Windows.UI.Notifications.ToastNotificationManager,Windows.UI.Notifications,ContentType=WindowsRuntime]>$null;` +
        `$x=[Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent(1);` +
        `$x.GetElementsByTagName('text')[0].AppendChild($x.CreateTextNode($m))>$null;` +
        `[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('airmedic').Show([Windows.UI.Notifications.ToastNotification]::new($x))`;
      // The text goes through an environment variable: arguments after -Command are parsed as code.
      execFile('powershell', ['-NoProfile', '-NonInteractive', '-Command', script], { env: { ...process.env, AIRMEDIC_NOTIFY: msg } }, ignore);
    } else {
      execFile('notify-send', [title, msg], ignore);
    }
  } catch { /* best effort */ }
}

async function sendWebhook(url: string, event: AlertEvent): Promise<void> {
  try {
    await fetch(url, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      redirect: 'error',
      signal: AbortSignal.timeout(10_000),
      body: JSON.stringify({
        text: `airmedic: ${event.message}`,
        timestamp: event.timestamp,
        metric: event.rule.metric,
        value: event.value,
        threshold: event.rule.threshold,
      }),
    });
  } catch { /* best effort */ }
}

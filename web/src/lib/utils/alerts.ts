import type { AlertEvent } from '$lib/types';
import type { Vars } from '$lib/i18n';

type T = (key: string, vars?: Vars) => string;

const UNITS: Record<string, string> = { latency: 'ms', download: 'Mbps', upload: 'Mbps' };

export function metricLabel(t: T, metric: string): string {
  return UNITS[metric] ? t(`alerts.metric.${metric}`) : metric;
}

export function conditionLabel(t: T, condition: string): string {
  return condition === 'above' || condition === 'below' ? t(`alerts.condition.${condition}`) : condition;
}

/** Alert text in the dashboard's language, built from the event's data. */
export function alertMessage(t: T, e: AlertEvent): string {
  const metric = e.rule?.metric;
  if (!metric || !UNITS[metric]) return e.message;
  return t('alerts.message', {
    metric: t(`alerts.metric_name.${metric}`),
    value: Math.round(e.value * 100) / 100,
    unit: UNITS[metric],
    condition: conditionLabel(t, e.rule.condition).toLowerCase(),
    threshold: e.rule.threshold,
  });
}

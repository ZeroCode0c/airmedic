import { writable } from 'svelte/store';
import { api, postJson } from '$lib/api';
import type { AlertRule, AlertEvent } from '$lib/types';

export const alertRules = writable<AlertRule[]>([]);
export const alertEvents = writable<AlertEvent[]>([]);

export async function loadAlertRules() {
  const data = await api<{ rules?: AlertRule[] }>('/api/alerts');
  alertRules.set(data?.rules ?? []);
}

/** Throws ApiError with the server's message when the rule is rejected. */
export async function addRule(rule: Omit<AlertRule, 'id' | 'enabled'>) {
  await postJson('/api/alerts', { action: 'add', rule });
  await loadAlertRules();
}

export async function toggleRule(id: string, enabled: boolean) {
  await postJson('/api/alerts', { action: 'toggle', id, enabled });
  await loadAlertRules();
}

export async function deleteRule(id: string) {
  await postJson('/api/alerts', { action: 'delete', id });
  await loadAlertRules();
}

export async function loadAlertLog() {
  const data = await api<AlertEvent[]>('/api/alerts/log');
  alertEvents.set(Array.isArray(data) ? data : []);
}

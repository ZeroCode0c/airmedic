import { writable } from 'svelte/store';
import { translate } from '$lib/i18n';

/** True once the server answered 401: the session cookie is missing or stale. */
export const unauthorized = writable(false);

export class ApiError extends Error {
  constructor(message: string, readonly status: number) {
    super(message);
  }
}

/**
 * fetch() + JSON with consistent errors: throws ApiError carrying the server's
 * `error` field (or a translated fallback) for non-2xx answers and network failures.
 */
export async function api<T = unknown>(path: string, init?: RequestInit): Promise<T> {
  let res: Response;
  try {
    res = await fetch(path, { credentials: 'same-origin', ...init });
  } catch {
    throw new ApiError(translate('error.network'), 0);
  }
  if (res.status === 401) {
    unauthorized.set(true);
    throw new ApiError(translate('error.unauthorized'), 401);
  }
  let data: any = null;
  try {
    data = await res.json();
  } catch { /* empty or non-JSON body */ }
  if (!res.ok || (data && data.ok === false)) {
    throw new ApiError(data?.error || translate('error.http', { status: res.status }), res.status);
  }
  return data as T;
}

export function postJson<T = unknown>(path: string, body: unknown): Promise<T> {
  return api<T>(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
}

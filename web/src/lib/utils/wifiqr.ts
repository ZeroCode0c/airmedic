/** Escape a value for a `WIFI:` QR payload (`\ ; , : "` get a backslash). */
export function escapeWifiValue(value: string): string {
  return value.replace(/([\\;,:"])/g, '\\$1');
}

/** Standard `WIFI:` payload understood by phone cameras. */
export function wifiQrPayload(ssid: string, password: string, security = ''): string {
  if (!password) return `WIFI:T:nopass;S:${escapeWifiValue(ssid)};;`;
  const auth = security.toLowerCase().includes('wep') ? 'WEP' : 'WPA';
  return `WIFI:T:${auth};S:${escapeWifiValue(ssid)};P:${escapeWifiValue(password)};;`;
}

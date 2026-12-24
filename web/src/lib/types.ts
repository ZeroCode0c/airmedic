export interface BandwidthPoint {
  timestamp: number;
  downloadMbps: number;
  uploadMbps: number;
}

export interface LatencyPoint {
  timestamp: number;
  /** Round-trip time in ms; -1 means the probe timed out. */
  ms: number;
}

export interface TickEvent {
  bw: BandwidthPoint;
  lat: LatencyPoint;
  totalRx: string;
  totalTx: string;
}

export interface HistoryEvent {
  bandwidth: BandwidthPoint[];
  latency: LatencyPoint[];
  totalRx: string;
  totalTx: string;
}

export interface InfoEvent {
  localIP: string;
  gateway: string;
  dns: { address: string; provider: string }[];
  startedAt: number;
}

export type AlertMetric = 'latency' | 'download' | 'upload';
export type AlertCondition = 'above' | 'below';

export interface AlertEvent {
  rule: { id: string; metric: string; condition: string; threshold: number };
  value: number;
  message: string;
  timestamp: number;
}

export interface NetworkDevice {
  ip: string;
  mac: string;
  hostname: string;
  type: string;
}

export interface SavedNetwork {
  name: string;
  security?: string;
}

export interface AlertRule {
  id: string;
  enabled: boolean;
  metric: string;
  condition: string;
  threshold: number;
  webhookUrl?: string;
}

import { describe, it, expect } from 'vitest';
import { signalQuality, percentToDbm, estimateCongestion } from '../src/utils/wifi.js';

describe('signalQuality', () => {
  it('grades dBm values', () => {
    expect(signalQuality(-30)).toBe('excellent');
    expect(signalQuality(-50)).toBe('excellent');
    expect(signalQuality(-51)).toBe('good');
    expect(signalQuality(-60)).toBe('good');
    expect(signalQuality(-70)).toBe('fair');
    expect(signalQuality(-80)).toBe('weak');
    expect(signalQuality(-81)).toBe('very_weak');
  });
  it('regression: a missing reading (0 or null) is unknown, not excellent', () => {
    expect(signalQuality(0)).toBe('unknown');
    expect(signalQuality(null)).toBe('unknown');
    expect(signalQuality(NaN)).toBe('unknown');
  });
});

describe('percentToDbm', () => {
  it('maps 0–100 % to -100…-50 dBm', () => {
    expect(percentToDbm(100)).toBe(-50);
    expect(percentToDbm(50)).toBe(-75);
    expect(percentToDbm(0)).toBe(-100);
  });
});

describe('estimateCongestion', () => {
  it('counts overlapping 2.4 GHz channels (within 4)', () => {
    expect(estimateCongestion(6, '2.4', [1, 3, 6, 9, 11, 36])).toEqual({ level: 'medium', count: 3 });
    expect(estimateCongestion(1, '2.4', [11, 36])).toEqual({ level: 'low', count: 0 });
  });
  it('counts only the same channel on 5 GHz', () => {
    expect(estimateCongestion(149, '5', [149, 153, 1, 36])).toEqual({ level: 'low', count: 1 });
    expect(estimateCongestion(36, '5', Array(8).fill(36))).toEqual({ level: 'high', count: 8 });
  });
  it('says nothing without a scan', () => {
    expect(estimateCongestion(6, '2.4', null).level).toBe('unknown');
    expect(estimateCongestion(null, '', [1]).level).toBe('unknown');
  });
});

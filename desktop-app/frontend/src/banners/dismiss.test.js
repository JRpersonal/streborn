import { beforeEach, describe, expect, it, vi } from 'vitest';
import { dismissWarn, holdDismissed, warnDismissed, warnDismissedAt } from './dismiss.js';

const A = { host: '192.0.2.10', deviceID: 'device-a' };
const B = { host: '192.0.2.11', deviceID: 'device-b' };
let kept;
const keys = () => [...kept.keys()];

describe('a dismissed message belongs to the speaker, not to its address', () => {
  beforeEach(() => {
    kept = new Map();
    vi.stubGlobal('localStorage', {
      getItem: (k) => kept.get(k) ?? null, setItem: (k, v) => kept.set(k, String(v)), removeItem: (k) => kept.delete(k),
    });
  });

  it('stays away at a new address, and does not go to the next speaker there', () => {
    dismissWarn(A, 'conflict');
    expect(warnDismissed({ ...A, host: '192.0.2.77' }, 'conflict')).toBe(true);
    expect(warnDismissed({ ...B, host: A.host }, 'conflict')).toBe(false);
  });

  it('takes over an entry an older version kept by address', () => {
    localStorage.setItem('warnDismiss:192.0.2.10:ssh', '1700000000000');
    expect(warnDismissed(B, 'ssh')).toBe(false);
    expect(warnDismissedAt(A, 'ssh')).toBe(1700000000000);
    expect(keys()).toEqual(['warnDismiss:device-a:ssh']);
    expect(warnDismissed({ ...A, host: '192.0.2.77' }, 'ssh')).toBe(true);
    expect(warnDismissed({ ...B, host: A.host }, 'ssh')).toBe(false);
  });

  it('keeps the newer one of the two', () => {
    dismissWarn(A, 'weakwifi', 2000);
    localStorage.setItem('warnDismiss:192.0.2.10:weakwifi', '1000');
    expect(warnDismissedAt(A, 'weakwifi')).toBe(2000);
  });

  it('works by address for a speaker without a device id, and by the old spelling', () => {
    dismissWarn({ host: A.host }, 'ssh');
    expect(warnDismissed({ host: A.host }, 'ssh')).toBe(true);
    localStorage.setItem('warnDismiss:device-b:ssh', '1');
    expect(warnDismissed({ host: B.host, deviceId: 'device-b' }, 'ssh')).toBe(true);
  });

  it('a refused long press comes back after an hour', () => {
    const box = { ...A, holdRefusedSlot: '3', holdRefusedSource: 'SPOTIFY' };
    dismissWarn(box, 'hold-3-SPOTIFY', 1000);
    expect(holdDismissed({ ...box, host: '192.0.2.77' }, 3_000_000)).toBe(true);
    expect(holdDismissed(box, 3_700_000)).toBe(false);
  });
});

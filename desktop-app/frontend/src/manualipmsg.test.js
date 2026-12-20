import { describe, it, expect } from 'vitest';
import { manualIpErrorKey } from './manualipmsg.js';

describe('manualIpErrorKey', () => {
  it('names the Mac permission when the Go side found it (#2671)', () => {
    const goErr = 'no SoundTouch answered at 192.0.2.27.\n\nYour Mac is on the same network as the speaker, but macOS may not be letting ST Reborn reach it. That is usually the Local Network permission. Open System Settings > Privacy & Security > Local Network and switch ST Reborn on.';
    expect(manualIpErrorKey(goErr)).toBe('speaker.manualIpMacPermission');
    expect(manualIpErrorKey(new Error(goErr))).toBe('speaker.manualIpMacPermission');
  });
  it('keeps the generic line for everything else', () => {
    expect(manualIpErrorKey('no SoundTouch answered at 192.0.2.27. Check the address, and that this PC and the speaker are on the same network')).toBe('speaker.manualIpNotFound');
    expect(manualIpErrorKey(undefined)).toBe('speaker.manualIpNotFound');
    expect(manualIpErrorKey(new Error('no addBoxByIp'))).toBe('speaker.manualIpNotFound');
  });
});

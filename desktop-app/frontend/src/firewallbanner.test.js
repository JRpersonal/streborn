import { describe, it, expect } from 'vitest';
import { firewallBannerView, firewallUnblockToast, firewallSuspectGate, speakersAnswer } from './firewallbanner.js';

const t = (k, p) => (p ? `${k}:${JSON.stringify(p)}` : k);
const blocked = { supported: true, checked: true, blocked: true, publicNetwork: false };

describe('firewallBannerView', () => {
  it('shows the banner for a confirmed block, private networks only', () => {
    const v = firewallBannerView(blocked, t);
    expect(v.title).toBe('firewall.bannerTitle');
    expect(v.primary).toEqual({ label: 'firewall.allowButton', includePublic: false });
    expect(v.secondary).toBeNull();
    expect(v.note).toBe('');
  });

  it('asks about Public when the PC is on a public network', () => {
    const v = firewallBannerView({ ...blocked, publicNetwork: true }, t);
    expect(v.note).toBe('firewall.publicNote');
    expect(v.primary.includePublic).toBe(true);
    expect(v.secondary).toEqual({ label: 'firewall.allowPrivateOnly', includePublic: false });
  });

  it('stays down without a confirmed block', () => {
    expect(firewallBannerView(null, t)).toBeNull();
    expect(firewallBannerView({ supported: false }, t)).toBeNull();
    expect(firewallBannerView({ ...blocked, checked: false }, t)).toBeNull();
    expect(firewallBannerView({ ...blocked, blocked: false, error: 'x' }, t)).toBeNull();
    expect(firewallBannerView(blocked, t, { dismissed: true })).toBeNull();
  });

  // #1215: block rules on a laptop where speakers are found and updates work
  // are not a block worth a banner on every start.
  it('stays down while speakers are found', () => {
    expect(firewallBannerView(blocked, t, { speakersFound: true })).toBeNull();
  });

  it('comes back when an install waited in vain, even with speakers found', () => {
    expect(firewallBannerView(blocked, t, { speakersFound: true, installSuspect: true })).not.toBeNull();
  });

  // #1215 again: the start-up check ran before the first sweep came back and
  // read its not-yet-filled list as "no speakers".
  it('waits for the first discovery sweep before it shows', () => {
    expect(firewallBannerView(blocked, t, { discoveryPending: true })).toBeNull();
    expect(firewallBannerView(blocked, t, { discoveryPending: false })).not.toBeNull();
    expect(firewallBannerView(blocked, t, { discoveryPending: true, installSuspect: true })).not.toBeNull();
  });
});

describe('firewallUnblockToast', () => {
  it('reports success, a declined prompt and a failure apart', () => {
    expect(firewallUnblockToast({ ok: true }, t)).toEqual({ ok: true, text: 'firewall.allowed' });
    expect(firewallUnblockToast({ ok: false, declined: true }, t)).toEqual({ ok: false, text: 'firewall.declined' });
    expect(firewallUnblockToast({ ok: false, error: 'boom' }, t).text).toBe('firewall.failed:{"err":"boom"}');
    expect(firewallUnblockToast(null, t).ok).toBe(false);
  });
});

describe('firewallSuspectGate', () => {
  it('lets each signal through once', () => {
    const gate = firewallSuspectGate();
    expect(gate('empty')).toBe(true);
    expect(gate('empty')).toBe(false);
    expect(gate('install')).toBe(true);
  });
});

describe('speakersAnswer', () => {
  it('a speaker that only announces itself is no found speaker, one that answered before is', () => {
    expect(speakersAnswer([])).toBe(false);
    expect(speakersAnswer(null)).toBe(false);
    expect(speakersAnswer([{ host: '192.0.2.61', offline: true }])).toBe(false);
    // Switched off since: no reason to blame the firewall (#1215).
    expect(speakersAnswer([{ host: '192.0.2.62', offline: true, offlineSinceSec: 600 }])).toBe(true);
    expect(speakersAnswer([{ host: '192.0.2.61', offline: true }, { host: '192.0.2.63' }])).toBe(true);
  });
});

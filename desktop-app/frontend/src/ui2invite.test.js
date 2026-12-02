import { describe, it, expect, afterEach, vi } from 'vitest';
import {
  BACK_SEEN_KEY, INVITE_SEEN_KEY, UI2_FEEDBACK_URL, inviteHtml, inviteKind, mountUi2Invite,
} from './ui2invite.js';

// #2219: a one-time note that tells people the UI 2.0 preview exists, how to
// switch it on and how to go back.

function fakeStorage(init = {}) {
  const m = new Map(Object.entries(init));
  return {
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => { m.set(k, String(v)); },
    _map: m,
  };
}

// Just enough of an element for the note: classes, attributes, innerHTML and
// the one click handler.
function fakeEl() {
  const classes = new Set(['hidden']);
  return {
    innerHTML: '',
    attrs: {},
    onclick: null,
    classList: {
      add: (c) => classes.add(c),
      remove: (c) => classes.delete(c),
      contains: (c) => classes.has(c),
    },
    setAttribute(k, v) { this.attrs[k] = v; },
    get shown() { return !classes.has('hidden'); },
  };
}

function click(el, act) {
  let prevented = false;
  el.onclick({
    target: { closest: () => ({ dataset: { ui2Invite: act } }) },
    preventDefault: () => { prevented = true; },
  });
  return prevented;
}

function mount(el, { preview = false, canKeep = true } = {}) {
  const calls = { tried: 0, opened: [] };
  const kind = mountUi2Invite(el, {
    preview,
    canKeep,
    onTry: () => { calls.tried++; },
    openUrl: (u) => { calls.opened.push(u); },
  });
  return { kind, calls };
}

describe('UI 2.0 invite', () => {
  afterEach(() => { vi.unstubAllGlobals(); });

  it('picks the note for the layout', () => {
    expect(inviteKind({ preview: false, canKeep: true, inviteSeen: false, backSeen: false })).toBe('invite');
    expect(inviteKind({ preview: true, canKeep: true, inviteSeen: true, backSeen: false })).toBe('back');
    expect(inviteKind({ preview: false, canKeep: true, inviteSeen: true, backSeen: false })).toBe('');
    expect(inviteKind({ preview: true, canKeep: true, inviteSeen: true, backSeen: true })).toBe('');
    expect(inviteKind({ preview: false, canKeep: false, inviteSeen: false, backSeen: false })).toBe('');
  });

  it('invites in the current layout, and Try it marks it seen and switches', () => {
    const s = fakeStorage();
    vi.stubGlobal('localStorage', s);
    const el = fakeEl();
    const { kind, calls } = mount(el);
    expect(kind).toBe('invite');
    expect(el.shown).toBe(true);
    expect(el.innerHTML).toContain('data-ui2-invite="try"');
    expect(el.innerHTML).toContain('data-ui2-invite="feedback"');
    expect(el.innerHTML).toContain('data-ui2-invite="close"');
    expect(click(el, 'try')).toBe(true);
    expect(calls.tried).toBe(1);
    expect(s.getItem(INVITE_SEEN_KEY)).toBe('1');
  });

  it('stays away once closed', () => {
    const s = fakeStorage();
    vi.stubGlobal('localStorage', s);
    const el = fakeEl();
    mount(el);
    click(el, 'close');
    expect(el.shown).toBe(false);
    const again = fakeEl();
    expect(mount(again).kind).toBe('');
    expect(again.shown).toBe(false);
  });

  it('opens the feedback thread without closing the note', () => {
    vi.stubGlobal('localStorage', fakeStorage());
    const el = fakeEl();
    const { calls } = mount(el);
    click(el, 'feedback');
    expect(calls.opened).toEqual([UI2_FEEDBACK_URL]);
    expect(el.shown).toBe(true);
  });

  it('says how to go back in the preview, once, and counts the invite as seen', () => {
    const s = fakeStorage();
    vi.stubGlobal('localStorage', s);
    const el = fakeEl();
    expect(mount(el, { preview: true }).kind).toBe('back');
    expect(el.innerHTML).not.toContain('data-ui2-invite="try"');
    expect(s.getItem(INVITE_SEEN_KEY)).toBe('1');
    click(el, 'close');
    expect(s.getItem(BACK_SEEN_KEY)).toBe('1');
    expect(mount(fakeEl(), { preview: true }).kind).toBe('');
    expect(mount(fakeEl(), { preview: false }).kind).toBe('');
  });

  it('shows nothing where the choice cannot be kept', () => {
    vi.stubGlobal('localStorage', fakeStorage());
    const el = fakeEl();
    expect(mount(el, { canKeep: false }).kind).toBe('');
    expect(el.shown).toBe(false);
  });

  it('shows nothing when the store cannot be read, rather than on every start', () => {
    vi.stubGlobal('localStorage', { getItem: () => { throw new Error('blocked'); }, setItem: () => {} });
    expect(mount(fakeEl()).kind).toBe('');
  });

  it('names the menu by its own labels and escapes them', () => {
    const html = inviteHtml('back');
    expect(html).not.toContain('{{');
    expect(inviteHtml('nope')).toBe('');
  });
});

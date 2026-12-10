import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

// The phone remote (internal/webui/assets/index.html) repainted its mute glyph
// only from /api/box/settings, which it reads on load and on a return to the
// page, so a mute set in the desktop app or with the speaker's remote never
// showed while the page stayed open (#1748). The 5 s status poll now carries
// the agent's flag in X-STR-Muted and statusMute paints it. Lifted off the
// served page, the same way phonestoppedkey.test.js does it.

const here = dirname(fileURLToPath(import.meta.url));
const page = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8');

function lift(signature) {
  const start = page.indexOf(signature);
  expect(start, `${signature} missing from the phone page`).toBeGreaterThan(-1);
  const end = page.indexOf('\n}\n', start);
  return page.slice(start, end + 2);
}

// renderMute names the button for what it acts on, and statusMute leaves the
// group's button alone (#2113), so the scope helpers come along.
const src = [
  lift('function renderMute('), lift('function shownMuted('), lift('function statusMute('),
  lift('function groupMuteScope('), lift('function paintMuteLabel('),
].join('\n');

function load(muteUntil = 0, scope = { grouped: false, volScope: 'one' }) {
  const attrs = { 'aria-pressed': 'false' };
  const button = {
    innerHTML: '',
    paints: 0,
    setAttribute(k, v) {
      attrs[k] = v;
      this.paints++;
    },
    getAttribute: (k) => attrs[k],
    classList: { toggle() {} },
  };
  const fns = new Function('document', 'env',
    `var muteUntil = env.muteUntil; var zone = { grouped: env.grouped }; var volScope = env.volScope;
     var T = { mute: 'Mute', grpMuteAria: 'Mute the whole group', grpUnmuteAria: 'Unmute the whole group' };
     ${src}; return { statusMute, shownMuted, renderMute };`)(
    { getElementById: (id) => (id === 'volMute' ? button : null) },
    { muteUntil, grouped: scope.grouped, volScope: scope.volScope },
  );
  return { ...fns, button, attrs };
}

describe('phone page mute glyph from the status poll', () => {
  it('shows a mute set elsewhere, and its lifting', () => {
    const p = load();
    p.statusMute('1');
    expect(p.shownMuted()).toBe(true);
    p.statusMute('0');
    expect(p.shownMuted()).toBe(false);
  });

  it('keeps the glyph when the agent does not know the flag', () => {
    const p = load();
    p.statusMute('1');
    p.statusMute(null);
    p.statusMute('');
    expect(p.shownMuted()).toBe(true);
  });

  it('does not flip the glyph back right after a press on the phone', () => {
    const p = load(Date.now() + 10000);
    p.statusMute('1');
    expect(p.shownMuted()).toBe(false);
    expect(p.button.paints).toBe(0);
  });

  // On the group slider the button is the group's (#2113): this speaker's own
  // flag from the status header must not paint over the group's state.
  it('leaves the group button to the group', () => {
    const p = load(0, { grouped: true, volScope: 'group' });
    p.statusMute('1');
    expect(p.shownMuted()).toBe(false);
    p.renderMute(true);
    expect(p.attrs['aria-label']).toBe('Unmute the whole group');
    p.renderMute(false);
    expect(p.attrs['aria-label']).toBe('Mute the whole group');
  });

  it('names the button for this speaker on its own slider', () => {
    const p = load(0, { grouped: true, volScope: 'one' });
    p.statusMute('1');
    expect(p.shownMuted()).toBe(true);
    expect(p.attrs['aria-label']).toBe('Mute');
  });

  it('does not repaint every poll when nothing changed', () => {
    const p = load();
    p.statusMute('0');
    p.statusMute('0');
    expect(p.button.paints).toBe(0);
  });
});

// The group's mute button reads "muted" only when every speaker of the group
// is (#2113). A member this page has just muted counts at once, before the
// zone poll has caught up; a member that did not answer says nothing.
describe('phone page group mute state', () => {
  const groupSrc = [lift('function groupAllMuted('), lift('function memberShownMuted(')].join('\n');
  const load = () => new Function(
    `var MEMBER_SETTLE_MS = 2500; var memberMuteAt = {}, memberMuteVal = {};
     ${groupSrc}; return { groupAllMuted, memberMuteAt, memberMuteVal };`)();

  it('is muted only when every speaker that answered is', () => {
    const p = load();
    expect(p.groupAllMuted([{ ip: 'a', volume: 20, muted: true }, { ip: 'b', volume: 30, muted: true }])).toBe(true);
    expect(p.groupAllMuted([{ ip: 'a', volume: 20, muted: true }, { ip: 'b', volume: 30, muted: false }])).toBe(false);
    expect(p.groupAllMuted([{ ip: 'a', volume: 20, muted: true }, { ip: 'b', volume: -1, muted: false }])).toBe(true);
    expect(p.groupAllMuted([{ ip: 'a', volume: -1, muted: false }])).toBe(false);
    expect(p.groupAllMuted([])).toBe(false);
  });

  it('counts a member muted here a moment ago', () => {
    const p = load();
    p.memberMuteAt.b = Date.now();
    p.memberMuteVal.b = true;
    expect(p.groupAllMuted([{ ip: 'a', volume: 20, muted: true }, { ip: 'b', volume: 30, muted: false }])).toBe(true);
  });
});

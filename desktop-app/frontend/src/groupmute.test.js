// Mute for a whole group, and for one speaker inside it (#2113). The group's
// button mutes every speaker and shows "muted" only when every one is; one
// speaker is muted with the button in its own row and nowhere else.
import { describe, it, expect, beforeAll } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import { setLocale, t } from './i18n/index.js';
import {
  GROUP_MUTE_ID,
  groupAllMuted,
  groupMuteAfterPress,
  groupMuteView,
  memberMuteView,
  muteButtonHTML,
  zoneMuteAnswered,
} from './groupmute.js';
import { groupVolumeRowHTML } from './groupvolrow.js';

const here = dirname(fileURLToPath(import.meta.url));
const read = (rel) => readFileSync(join(here, rel), 'utf8');
const bundleDir = join(here, 'i18n', 'bundles');
const bundles = readdirSync(bundleDir).filter((f) => f.endsWith('.json'));

beforeAll(() => { setLocale('en'); });

describe('the group reads as muted', () => {
  it('only when every speaker that answered is muted', () => {
    expect(groupAllMuted([true, true, true])).toBe(true);
    expect(groupAllMuted([true, false, true])).toBe(false);
    // A speaker that did not answer says nothing either way.
    expect(groupAllMuted([true, undefined, true])).toBe(true);
    // Nobody answered: not a muted group.
    expect(groupAllMuted([undefined, undefined])).toBe(false);
    expect(groupAllMuted([])).toBe(false);
  });
});

describe('the buttons', () => {
  it('name what a press does, for the group and for one speaker', () => {
    expect(groupMuteView(t, false).label).toBe('Mute the whole group');
    expect(groupMuteView(t, true).label).toBe('Unmute the whole group');
    expect(memberMuteView(t, 'Kitchen', false).label).toBe('Mute Kitchen');
    expect(memberMuteView(t, 'Kitchen', true).label).toBe('Unmute Kitchen');
    expect(memberMuteView(t, 'Kitchen', true).pressed).toBe(true);
  });

  it('escape the speaker name', () => {
    const html = muteButtonHTML(memberMuteView(t, 'A "b" <c>', false), 'group-member-mute', 'data-host="h"');
    expect(html).toContain('aria-label="Mute A &quot;b&quot; &lt;c&gt;"');
    expect(html).toContain('aria-pressed="false"');
    expect(html).toContain('data-host="h"');
  });

  it('put the group mute in front of the group slider, where the speaker glyph was', () => {
    const html = groupVolumeRowHTML(t, false);
    expect(html).toContain(`id="${GROUP_MUTE_ID}"`);
    expect(html).toContain('aria-label="Mute the whole group"');
    expect(html.indexOf(GROUP_MUTE_ID)).toBeLessThan(html.indexOf('id="groupVolume"'));
  });
});

describe('the answer of a group mute', () => {
  const hosts = ['192.0.2.10', '192.0.2.11', '192.0.2.12'];

  it('gives every speaker its own flag, the main speaker by its isSelf row', () => {
    const res = {
      ok: true, muted: true, members: [
        { ip: '127.0.0.1', isSelf: true, muted: true, answered: true },
        { ip: '192.0.2.11', muted: true, answered: true },
        { ip: '192.0.2.12', muted: true, answered: true },
      ],
    };
    expect(zoneMuteAnswered(res)).toBe(true);
    expect(groupMuteAfterPress(res, hosts, '192.0.2.10', {})).toEqual({
      '192.0.2.10': true, '192.0.2.11': true, '192.0.2.12': true,
    });
  });

  it('keeps the state a speaker came from when it did not answer', () => {
    const res = { ok: false, muted: true, members: [
      { ip: '127.0.0.1', isSelf: true, muted: true, answered: true },
      { ip: '192.0.2.11', muted: false, answered: false },
    ] };
    const before = { '192.0.2.10': false, '192.0.2.11': false, '192.0.2.12': true };
    expect(groupMuteAfterPress(res, hosts, '192.0.2.10', before)).toEqual({
      '192.0.2.10': true, '192.0.2.11': false, '192.0.2.12': true,
    });
  });

  it('an older agent without the endpoint is told apart', () => {
    expect(zoneMuteAnswered(null)).toBe(false);
    expect(zoneMuteAnswered({ ok: true })).toBe(false);
  });
});

describe('wiring', () => {
  const group = read('views/music/group.js');
  const volume = read('views/music/volume.js');

  it('the group button acts on every speaker, the row button on one', () => {
    expect(group).toContain('gm.onclick = () => setGroupMute(!groupMutedNow())');
    expect(group).toContain('setMemberMute(el.dataset.host, parseInt(el.dataset.port, 10), groupVol.muted[el.dataset.host] !== true)');
    expect(group).toContain('setZoneMute(boxes[0], want)');
    // An older main speaker: every speaker through its own agent.
    expect(group).toContain('boxes.map((b) => setBoxMute(b, want))');
  });

  // In UI 2.0 the player's own mute stands beside the group slider while a
  // group plays: there it is the group's.
  it('hands the player mute to the group in UI 2.0', () => {
    expect(volume).toContain('if (mainMuteIsGroups()) { pressGroupMute(); return; }');
    expect(group).toContain("player.classList.contains('is-grouped')");
    // The speaker's own flag must not paint over the group's state there.
    expect(volume).toMatch(/Date\.now\(\) >= \(state\.muteUntil \|\| 0\) && !mainMuteIsGroups\(\)/);
  });
});

describe('the strings', () => {
  it('are in every bundle', () => {
    expect(bundles.length).toBeGreaterThanOrEqual(14);
    for (const f of bundles) {
      const b = JSON.parse(read(join('i18n', 'bundles', f)));
      for (const k of ['group.muteAll', 'group.unmuteAll', 'group.memberMute', 'group.memberUnmute']) {
        expect(b[k], `${k} missing in ${f}`).toBeTruthy();
        expect(b[k]).not.toContain('—');
      }
      expect(b['group.memberMute']).toContain('{{name}}');
      expect(b['group.memberUnmute']).toContain('{{name}}');
    }
  });
});

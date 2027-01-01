// One sign, one meaning (discussion #2796): the crown is a group's main
// speaker and the pin a permanent group, in the app and on the phone page. The
// star stays a favourite and the loop stays Repeat.
import { describe, it, expect } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { CROWN_ICON, PIN_ICON, REPEAT_ICON } from './glyphs.js';
import { mainMarkHTML, permanentBadgeHTML } from './groupmarks.js';
import { listPillHTML } from './shell2/speakers/list.js';
import { setLocale, t } from './i18n/index.js';

setLocale('en');
const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const STAR = /&#9733;|&#9734;|\\u260[56]|[\u2605\u2606]/;
const LOOP = /&#128257;|\u{1F501}|REPEAT/u;

describe('the marks of a group', () => {
  it('a crown and a pin, each beside its words', () => {
    expect(mainMarkHTML()).toContain(`${CROWN_ICON} ${t('multiroom.mainBadge')}`);
    expect(mainMarkHTML()).not.toMatch(STAR);
    expect(permanentBadgeHTML()).toContain(`${PIN_ICON} ${t('speaker.permanentBadge')}`);
    expect(permanentBadgeHTML()).not.toContain(REPEAT_ICON);
    expect(listPillHTML('fixedGroup')).toContain(PIN_ICON);
    expect(listPillHTML('stereoPair')).not.toContain(PIN_ICON);
  });

  it('no file that draws a group has a star or a loop', () => {
    for (const f of ['groupmarks.js', 'views/boxpicker.js', 'views/multiroom.js', 'shell2/speakers.js', 'shell2/speakers/groups.js', 'shell2/speakers/list.js']) {
      expect(read(`./${f}`), f).not.toMatch(STAR);
      expect(read(`./${f}`), f).not.toMatch(LOOP);
    }
  });

  it('the hint above the speaker cards names the crown, in every language', () => {
    const star = /star\b|stern|stjern|stjärn|estrel|toile|stella|tähti|žvaigžd|zvaigz|gwiazd|yıldız|зірочк|نجمة|星/i;
    for (const f of readdirSync(new URL('./i18n/bundles', import.meta.url))) {
      expect(JSON.parse(read(`./i18n/bundles/${f}`))['multiroom.pickHint'], f).not.toMatch(star);
    }
  });

  it('the phone page marks its group cards the same way', () => {
    const page = read('../../../internal/webui/assets/index.html');
    const fn = (name) => page.slice(page.indexOf(`function ${name}(`)).split('\n}\n')[0];
    expect(fn('mainMark')).toContain('CROWN_ICON');
    expect(fn('groupHead')).toContain('PIN_ICON');
    for (const name of ['renderMembers', 'loadRemembered']) {
      expect(fn(name), name).toContain('mainMark()');
      expect(fn(name), name).not.toMatch(STAR);
    }
    // Another main speaker draws the list again.
    expect(fn('memberRowsSig')).toContain('m.isMaster');
    // Every language names the main speaker.
    expect(page.match(/\bmainSpk:"[^"]+"/g)).toHaveLength(page.match(/\bpermGrp:"/g).length);
  });
});

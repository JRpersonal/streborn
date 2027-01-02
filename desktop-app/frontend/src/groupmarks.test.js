// One sign, one meaning (discussion #2796): the crown is a group's main
// speaker and the lock a permanent group, in the app and on the phone page. The
// star stays a favourite and the loop stays Repeat.
import { describe, it, expect } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { CROWN_ICON, LOCK_ICON, REPEAT_ICON } from './glyphs.js';
import { mainMarkHTML, permanentBadgeHTML } from './groupmarks.js';
import { listPillHTML } from './shell2/speakers/list.js';
import { setLocale, t } from './i18n/index.js';

setLocale('en');
const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const STAR = /&#9733;|&#9734;|\\u260[56]|[\u2605\u2606]/;
const LOOP = /&#128257;|\u{1F501}|REPEAT/u;

describe('the marks of a group', () => {
  it('a crown and a lock, each beside its words', () => {
    expect(mainMarkHTML()).toContain(`${CROWN_ICON} ${t('multiroom.mainBadge')}`);
    expect(mainMarkHTML()).not.toMatch(STAR);
    expect(permanentBadgeHTML()).toContain(`${LOCK_ICON} ${t('speaker.permanentBadge')}`);
    expect(permanentBadgeHTML()).not.toContain(REPEAT_ICON);
    expect(listPillHTML('fixedGroup')).toContain(LOCK_ICON);
    expect(listPillHTML('stereoPair')).not.toContain(LOCK_ICON);
  });

  it('"Fixed group" is quiet words, not an outlined pill', () => {
    expect(listPillHTML('fixedGroup')).toContain('u-pill--plain');
    expect(read('./shell2/speakers/groups.js')).toContain("pillHTML('plain', 'ui2.speakers.groups.pillFixed', LOCK_ICON)");
    expect(read('./shell2/shell2.css')).toMatch(/\.u-pill--plain \{[^}]*border-color: transparent; color: var\(--u-muted\);/);
    expect(read('./style.css')).not.toMatch(/\.box-group-perm \{[^}]*(border|--bg-color|--brand)/);
  });

  it('no file that draws a group has a star or a loop', () => {
    for (const f of ['groupmarks.js', 'views/boxpicker.js', 'views/multiroom.js', 'shell2/speakers.js', 'shell2/speakers/groups.js', 'shell2/speakers/list.js']) {
      expect(read(`./${f}`), f).not.toMatch(STAR);
      expect(read(`./${f}`), f).not.toMatch(LOOP);
    }
  });

  it('the lock means a permanent group and nothing else', () => {
    // A password or a secured network must not wear it too.
    const files = readdirSync(new URL('.', import.meta.url), { recursive: true })
      .map((f) => String(f).replace(/\\/g, '/')).filter((f) => f.endsWith('.js') && !f.endsWith('.test.js'));
    expect(files.filter((f) => read(`./${f}`).includes('LOCK_ICON')).sort()).toEqual([
      'glyphs.js', 'groupmarks.js', 'shell2/grouplock.js', 'shell2/speakers.js', 'shell2/speakers/groups.js', 'shell2/speakers/list.js', 'views/multiroom.js']);
    const page = read('../../../internal/webui/assets/index.html');
    expect(page.match(/LOCK_ICON/g)).toHaveLength(2);
    for (const text of [page, ...files.map((f) => read(`./${f}`)), ...readdirSync(new URL('./i18n/bundles', import.meta.url)).map((f) => read(`./i18n/bundles/${f}`))]) {
      expect(/[\u{1F50F}\u{1F510}\u{1F512}\u{1F513}]|&#12827[45];/u.test(text)).toBe(false);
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
    expect(fn('groupHead')).toContain('LOCK_ICON');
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

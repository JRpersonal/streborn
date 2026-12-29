// The UI 2.0 Speakers area skeleton (#1287, phase 3): the routes, the list's
// rows, one speaker's frame with its six tabs, and the rules every part
// keeps (import without a DOM, CSS only under html.ui2, only known tokens).
import { describe, it, expect, afterEach } from 'vitest';
import { readdirSync, readFileSync } from 'node:fs';
import {
  ROUTE_VIEW, SPEAKER_ROUTES, SPEAKER_TABS, SPEAKER_TAB_LABEL_KEYS, SPEAKERS_AREA_VIEWS, SUBNAV,
  TAB_FALLBACK, homeRoute, inSpeakersArea, subnavIds, subnavSelected, subnavStatus, normalizeTab, routeOfView,
  speakerTabs, tabIn,
} from './routes.js';
import { speakerFrameHTML, speakerHead, tabsLabel } from './speaker.js';
import { mountGroups } from './groups.js';
import * as router from './index.js';
import { aimKeyEditor, keyEditorAim, resetKeyEditor } from './keyeditor.js';
import { setLocale } from '../../i18n/index.js';
import { state } from '../../state.js';
import { shellMarkup } from '../markup.js';
import en from '../../i18n/bundles/en.json';

setLocale('en');

const css = Object.fromEntries(['speakers', 'list', 'speaker', 'groups']
  .map((n) => [n, readFileSync(new URL(`./${n}.css`, import.meta.url), 'utf8')]));
const shellCss = readFileSync(new URL('../shell2.css', import.meta.url), 'utf8');

describe('routes', () => {
  it('maps every route to the view the classic tab opens, the list to its own', () => {
    expect(SPEAKER_ROUTES).toEqual(['list', 'speaker', 'groups', 'add']);
    expect(ROUTE_VIEW).toEqual({ list: 'speakers', speaker: 'settings', groups: 'multiroom', add: 'setup' });
    expect(SPEAKERS_AREA_VIEWS).toEqual(['speakers', 'settings', 'multiroom', 'setup']);
    for (const r of SPEAKER_ROUTES) expect(routeOfView(ROUTE_VIEW[r])).toBe(r);
  });

  it('leaves the music views and Wishes outside the area', () => {
    for (const v of ['box', 'library', 'recent', 'spotify', 'wishes', '', undefined]) {
      expect(routeOfView(v)).toBe('');
      expect(inSpeakersArea(v)).toBe(false);
    }
  });

  it('has six tabs in the mockup order, Display after Sound, each with a label', () => {
    expect(SPEAKER_TABS).toEqual(['overview', 'sound', 'display', 'network', 'keys', 'maintenance']);
    for (const k of SPEAKER_TABS) expect(en[SPEAKER_TAB_LABEL_KEYS[k]], k).toBeTruthy();
    expect(en['ui2.speakers.tab.display']).toBe('Display');
    expect(normalizeTab('sound')).toBe('sound');
    expect(normalizeTab('display')).toBe('display');
    expect(normalizeTab('nope')).toBe('overview');
    expect(normalizeTab()).toBe('overview');
  });

  it('offers Display only on a speaker that has a display', () => {
    for (const model of ['SoundTouch 20', 'SoundTouch 30', 'SoundTouch Portable', 'Wave SoundTouch', 'SoundTouch 300', '']) {
      expect(speakerTabs({ host: '192.0.2.1', model }), model).toEqual([...SPEAKER_TABS]);
    }
    for (const model of ['SoundTouch 10', 'SoundTouch Wireless Link Adapter', 'SA-5']) {
      expect(speakerTabs({ host: '192.0.2.1', model }), model).toEqual(['overview', 'sound', 'network', 'keys', 'maintenance']);
    }
    // No speaker chosen yet: the frame is built with all of them.
    expect(speakerTabs(null)).toEqual([...SPEAKER_TABS]);
  });

  it('hides Keys and alarms on a Pi speaker, which has no keys', () => {
    const pi = speakerTabs({ host: '192.0.2.1', model: 'Raspberry Pi', piSpeaker: true });
    expect(pi).toEqual(['overview', 'sound', 'display', 'network', 'maintenance']);
    expect(tabIn('keys', pi)).toBe('overview');
    // Both limits together on a speaker without a display as well.
    expect(speakerTabs({ host: '192.0.2.1', model: 'SoundTouch 10', piSpeaker: true }))
      .toEqual(['overview', 'sound', 'network', 'maintenance']);
    // The flag decides, not the model name: a SoundTouch with it loses Keys too.
    expect(speakerTabs({ host: '192.0.2.1', model: 'SoundTouch 20', piSpeaker: true }))
      .toEqual(['overview', 'sound', 'display', 'network', 'maintenance']);
    // A model name alone keeps the six tabs.
    expect(speakerTabs({ host: '192.0.2.1', model: 'Raspberry Pi' })).toEqual([...SPEAKER_TABS]);
  });

  it('opens Sound for Display where the speaker has none, and the tab asked for elsewhere', () => {
    const st10 = speakerTabs({ model: 'SoundTouch 10' });
    expect(TAB_FALLBACK).toEqual({ display: 'sound' });
    expect(tabIn('display', st10)).toBe('sound');
    expect(tabIn('display')).toBe('display');
    expect(tabIn('network', st10)).toBe('network');
    expect(tabIn('nope', st10)).toBe('overview');
  });

  it('offers the speaker\'s settings, Groups and Add speaker, each a tab of its own view', () => {
    expect(SUBNAV.map((s) => s.route)).toEqual(['speaker', 'groups', 'add']);
    for (const s of SUBNAV) expect(en[s.labelKey], s.labelKey).toBeTruthy();
    expect(subnavIds('groups')).toEqual({
      tab: 'ui2SpkSub-groups', name: 'ui2SpkSubName-groups', state: 'ui2SpkSubState-groups', view: 'view-multiroom',
    });
    expect(subnavIds('speaker').view).toBe('view-settings');
    expect(subnavIds('add').view).toBe('view-setup');
  });

  it('opens on the speaker you control, the list only without one', () => {
    expect(homeRoute({ host: '192.0.2.1', kind: 'STR' })).toBe('speaker');
    expect(homeRoute(null)).toBe('list');
    expect(homeRoute({ host: '' })).toBe('list');
    // A Bose original is never the controlled one; if it were, it has no
    // STR settings to open.
    expect(homeRoute({ host: '192.0.2.2', kind: 'stock' })).toBe('list');
  });

  it('selects the place of the route, and the settings on the list of every speaker', () => {
    const marks = (route) => SUBNAV.map((s) => subnavSelected(s.route, route));
    expect(marks('speaker')).toEqual([true, false, false]);
    expect(marks('groups')).toEqual([false, true, false]);
    expect(marks('add')).toEqual([false, false, true]);
    // The list is where another speaker's settings are chosen.
    expect(marks('list')).toEqual([true, false, false]);
    expect(marks('')).toEqual([false, false, false]);
    expect(subnavSelected('', '')).toBe(false);
  });

  it('names the speaker under the settings, counts the groups under Groups', () => {
    expect(subnavStatus('speaker', { name: 'Living Room' })).toEqual({ key: '', n: 0, text: 'Living Room', tone: 'muted' });
    expect(subnavStatus('speaker', {}).text).toBe('');
    expect(subnavStatus('groups', { n: 3 })).toEqual({ key: 'ui2.speakers.groupsActive', n: 3, text: '', tone: 'muted' });
    // Only saved groups that are not formed right now.
    expect(subnavStatus('groups', { n: 1, stored: true }).key).toBe('ui2.speakers.groupsSaved');
    expect(subnavStatus('groups', { n: 0 }).key).toBe('');
    expect(subnavStatus('groups', {}).key).toBe('');
    expect(subnavStatus('groups', { n: 'x' }).key).toBe('');
    expect(subnavStatus('add', { n: 4, name: 'x' })).toEqual({ key: '', n: 0, text: '', tone: 'muted' });
  });

  it('has the words of the status lines in every language, without a dash', () => {
    const dir = new URL('../../i18n/bundles/', import.meta.url);
    for (const f of readdirSync(dir).filter((x) => x.endsWith('.json'))) {
      const b = JSON.parse(readFileSync(new URL(f, dir), 'utf8'));
      for (const k of ['ui2.speakers.groupsActive', 'ui2.speakers.groupsSaved', 'ui2.nav.updatesCount']) {
        expect(b[k], `${f} ${k}`).toContain('{{n}}');
        expect(b[k], `${f} ${k}`).not.toContain('—');
      }
      expect(b['ui2.speakers.settings'], `${f} ui2.speakers.settings`).toBeTruthy();
    }
  });
});

describe('the shell markup', () => {
  const html = shellMarkup();

  it('holds the area head and the list view in the main pane, both hidden', () => {
    expect(html).toMatch(/id="ui2MainInner"><div class="spa" id="ui2SpkArea" hidden>/);
    expect(html).toContain('<div id="view-speakers" class="view hidden"></div>');
    expect(html).toContain('<div class="sps" id="ui2SpkPage" hidden></div>');
  });

  it('marks the Speakers entry with every view it stands for', () => {
    expect(html).toContain('data-view="speakers" data-views="speakers settings multiroom setup"');
    expect(html).not.toMatch(/ui2-nav-item[^>]*data-view="(settings|multiroom|setup)"/);
  });

  it('draws the row of places as the Music services tabs, named by the area title', () => {
    expect(html).toContain('<div class="spa-subnav tabrow" role="tablist" id="ui2SpkSubnav" aria-labelledby="ui2SpkAreaTitle">');
    expect(html).toContain('<h2 class="spa-title" id="ui2SpkAreaTitle">Speakers</h2>');
    const tabs = [...html.matchAll(/<button type="button" role="tab" class="spa-sub tabrow-tab" id="ui2SpkSub-(\w+)" data-route="\1" aria-controls="([^"]+)" aria-selected="(true|false)" tabindex="(0|-1)" aria-labelledby="ui2SpkSubName-\1 ui2SpkSubState-\1">/g)];
    expect(tabs.map((m) => m[1])).toEqual(['speaker', 'groups', 'add']);
    expect(tabs.map((m) => m[2])).toEqual(['view-settings', 'view-multiroom', 'view-setup']);
    // One Tab stop to start with; syncSpeakersArea moves it with the route.
    expect(tabs.map((m) => m[3])).toEqual(['true', 'false', 'false']);
    expect(tabs.map((m) => m[4])).toEqual(['0', '-1', '-1']);
    expect(html).toContain('<span class="spa-sub-name tabrow-name" id="ui2SpkSubName-speaker">Speaker settings</span>');
    expect(html).toContain('<span class="spa-sub-state tabrow-state" id="ui2SpkSubState-groups" data-tone="muted"></span>');
    // No badge left in the row: the count is the status line.
    expect(html).not.toContain('ui2GroupsBadge');
  });

  it('keeps the list of every speaker one click away, after the title and the tabs', () => {
    const at = (x) => html.indexOf(x);
    expect(html).toContain('<button type="button" class="u-btn u-btn--secondary spa-all" id="ui2SpkAll" data-route="list">'
      + '<span class="spa-all-text">All speakers</span><span class="u-badge" id="ui2SpkAllBadge" hidden></span></button>');
    expect(at('id="ui2SpkAreaTitle"')).toBeLessThan(at('id="ui2SpkSubnav"'));
    expect(at('id="ui2SpkSubnav"')).toBeLessThan(at('id="ui2SpkAll"'));
  });
});

// The list's cards, pills and actions: list.test.js.

describe('one speaker skeleton', () => {
  it('names the speaker, its model and address', () => {
    const head = speakerHead({ host: '192.0.2.1', friendlyName: 'Living Room', model: 'SoundTouch 20' });
    expect(head).toEqual({ name: 'Living Room', meta: 'SoundTouch 20 · 192.0.2.1' });
    expect(tabsLabel(head)).toBe('Settings for Living Room');
    expect(speakerHead(null)).toBeNull();
  });

  it('builds six tabs, one selected and the only tab stop, each panel named by its tab', () => {
    const html = speakerFrameHTML('sound');
    expect((html.match(/role="tab"/g) || []).length).toBe(6);
    expect((html.match(/role="tabpanel"/g) || []).length).toBe(6);
    expect((html.match(/aria-selected="true"/g) || []).length).toBe(1);
    expect(html).toContain('id="ui2SpkTab-sound" data-tab="sound" aria-controls="ui2SpkPanel-sound" aria-selected="true" tabindex="0"');
    expect(html).toContain('id="ui2SpkTab-overview" data-tab="overview" aria-controls="ui2SpkPanel-overview" aria-selected="false" tabindex="-1"');
    for (const k of SPEAKER_TABS) {
      expect(html).toContain(`id="ui2SpkPanel-${k}" data-tab="${k}" aria-labelledby="ui2SpkTab-${k}" tabindex="0"`);
    }
    expect((html.match(/role="tabpanel"[^>]*hidden/g) || []).length).toBe(5);
    for (const w of ['Overview', 'Sound', 'Display', 'Network', 'Keys and alarms', 'Maintenance']) expect(html).toContain(`>${w}</button>`);
    // Every tab of a speaker with a display is in the row.
    expect(html).not.toMatch(/role="tab"[^>]*hidden/);
  });

  it('hides the Display tab of a speaker without a display, and opens Sound for it', () => {
    const html = speakerFrameHTML('display', speakerTabs({ model: 'SoundTouch 10' }));
    expect(html).toMatch(/id="ui2SpkTab-display" data-tab="display"[^>]*tabindex="-1" hidden>Display<\/button>/);
    expect((html.match(/role="tab"[^>]*hidden/g) || []).length).toBe(1);
    expect(html).toContain('id="ui2SpkTab-sound" data-tab="sound" aria-controls="ui2SpkPanel-sound" aria-selected="true" tabindex="0">');
  });
});

describe('the speaker page reconnect loop', () => {
  const A = { host: '192.0.2.61', deviceID: 'A1', kind: 'str' };
  const B = { host: '192.0.2.62', deviceID: 'B1', kind: 'str' };
  const loop = () => ({ attempts: 8, max: 10, timer: setTimeout(() => {}, 60000) });
  const views = [];
  const reset = () => {
    Object.assign(state, { ui2Shell: true, boxes: [A, B], settingsBox: A, view: 'speakers', settingsReconnect: loop() });
    views.length = 0;
  };
  router.initSpeakersArea(null, {
    switchView: (v) => { views.push(v); state.view = v; },
    speakerPicked: (b) => { state.settingsBox = b; },
  });
  afterEach(() => {
    if (state.settingsReconnect && state.settingsReconnect.timer) clearTimeout(state.settingsReconnect.timer);
    Object.assign(state, { ui2Shell: false, settingsReconnect: null, view: '' });
  });

  it('starts from zero for the next speaker, whichever view opened it', () => {
    reset();
    expect(router.openSpeakers('speaker', { host: B.host })).toBe(true);
    expect(views).toEqual(['settings']);
    expect(state.settingsBox).toBe(B);
    expect(state.settingsReconnect).toBe(null);
  });

  // A hold on a Radio key: "Find a station" and "Choose a favorite" open this
  // speaker's key editor on that key (views/music/ui2keyedit.js).
  it('opens the page with a key aimed at the key editor', () => {
    reset();
    resetKeyEditor();
    expect(router.openSpeakers('speaker', { host: B.host, tab: 'keys', key: { slot: 8, mode: 'favorites' } })).toBe(true);
    expect(views).toEqual(['settings']);
    expect(state.settingsBox).toBe(B);
    expect(keyEditorAim()).toMatchObject({ host: B.host, slot: 8, mode: 'favorites' });
    // No key, no aim; an unknown mode is the station search.
    resetKeyEditor();
    router.openSpeakers('speaker', { host: B.host, tab: 'keys' });
    expect(keyEditorAim()).toBe(null);
    router.openSpeakers('speaker', { host: A.host, key: { slot: 3, mode: 'x' } });
    expect(keyEditorAim()).toMatchObject({ host: A.host, slot: 3, mode: 'find' });
    // A speaker not in the list goes to the list, with no aim.
    resetKeyEditor();
    router.openSpeakers('speaker', { host: '192.0.2.99', key: { slot: 3, mode: 'find' } });
    expect(keyEditorAim()).toBe(null);
    // An aim needs a speaker and a key; a new one replaces the last.
    aimKeyEditor({ host: A.host, slot: 0 });
    expect(keyEditorAim()).toBe(null);
    aimKeyEditor({ host: '', slot: 2 });
    expect(keyEditorAim()).toBe(null);
    aimKeyEditor({ host: A.host, slot: '4', mode: 'find' });
    aimKeyEditor({ host: B.host, slot: 5, mode: 'favorites' });
    expect(keyEditorAim()).toMatchObject({ host: B.host, slot: 5, mode: 'favorites' });
    resetKeyEditor();
    expect(keyEditorAim()).toBe(null);
  });

  it('keeps running for the same speaker, and stops once the page is left', () => {
    reset();
    state.view = 'settings';
    router.openSpeakers('speaker', { host: A.host });
    expect(state.settingsReconnect).not.toBe(null);
    router.syncSpeakersArea('settings');
    expect(state.settingsReconnect).not.toBe(null);
    router.syncSpeakersArea('speakers');
    expect(state.settingsReconnect).toBe(null);
  });
});

describe('every part', () => {
  it('imports without a DOM and does nothing without the shell', () => {
    // The import above already ran in node (no document): the trap that
    // blanked the app is a module-scope DOM access, and it would throw here.
    expect(router.openSpeakers('list')).toBe(false);
    expect(router.speakersRoute()).toEqual({ route: '', host: '', tab: '' });
    expect(() => router.syncSpeakersArea('speakers')).not.toThrow();
    expect(() => router.refreshSpeakersArea()).not.toThrow();
    expect(() => mountGroups({})).not.toThrow();
  });

  for (const [name, text] of Object.entries(css)) {
    it(`${name}.css sits under html.ui2 and uses only shell2.css tokens`, () => {
      const selectors = text.replace(/\/\*[\s\S]*?\*\//g, '').match(/[^{}]+(?=\{)/g) || [];
      expect(selectors.length).toBeGreaterThan(0);
      for (const sel of selectors) {
        for (const part of sel.split(',')) expect(part.trim(), `${name}.css`).toMatch(/^html\.ui2\b/);
      }
      for (const m of text.matchAll(/var\((--u-[a-z0-9-]+)\)/g)) {
        expect(shellCss, `${name}.css ${m[1]}`).toContain(`${m[1]}:`);
      }
    });
  }

  it('keeps 40px targets on the row of places and the tabs', () => {
    expect(css.speakers).toMatch(/\.spa-sub \{[^}]*min-height: var\(--u-target\)/);
    expect(shellCss).toMatch(/\.tabrow \.tabrow-tab \{[^}]*min-height: var\(--u-target\)/);
    expect(css.speaker).toMatch(/\.sps-tab \{[^}]*min-height: var\(--u-target\)/);
  });
});

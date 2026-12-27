// shell2/speakers/routes.js: the routes of the UI 2.0 Speakers area, as data
// (phase 3, #1287, docs/UI-2.0.md "Navigation, current and new").
//
// The Speakers area is one tab with four places under it, three of them tabs
// of its own (SUBNAV): the settings of the speaker you control (where the
// area opens), Groups and Add speaker; the list of every speaker hangs under
// the first tab and opens from its "All speakers" button (Jens, 2026-12-06:
// after choosing a speaker in the sidebar, the list was in the way of its
// settings). Three of the places ARE the views the classic tabs open, so
// their lifecycle (the settings load and reconnect loop, the Multi-room live
// poll, the setup drive scan) stays exactly where it is and works the same in
// both layouts; only the list is a view of its own, and it exists only in the
// preview:
//
//   route     view (state.view)   what it shows
//   list      speakers            every speaker with its state (list.js)
//   speaker   settings            one speaker, six tabs (speaker.js)
//   groups    multiroom           stereo pairs and fixed groups (groups.js)
//   add       setup               the setup wizard (../setup/wizard.js, phase 4)
//
// Who plays along right now is NOT a route: that stays in the sidebar speaker
// list ("+" and "-", phase 1). There is no output popover and no room switcher.
//
// Pure: no DOM, so the nav data (nav.js) and vitest can import it. The keys
// of a tab row (tabIndexFor) are tabrow.js. The one model fact the tabs need
// (which speakers have no display) comes from boxstate.js, pure as well.

import { boxIsPi, modelWithoutDisplay } from '../../boxstate.js';

export const SPEAKER_ROUTES = Object.freeze(['list', 'speaker', 'groups', 'add']);

export const ROUTE_VIEW = Object.freeze({
  list: 'speakers',
  speaker: 'settings',
  groups: 'multiroom',
  add: 'setup',
});

// Every view the Speakers entry of the sidebar stands for, the list first.
export const SPEAKERS_AREA_VIEWS = Object.freeze(SPEAKER_ROUTES.map((r) => ROUTE_VIEW[r]));

// The six tabs of one speaker, in the order they are shown. Display holds
// what the speaker's own display shows (its clock, the track, STR's messages,
// the splash and notices, the games on it); a speaker without a display has
// no Display tab (speakerTabs).
export const SPEAKER_TABS = Object.freeze(['overview', 'sound', 'display', 'network', 'keys', 'maintenance']);

export const SPEAKER_TAB_LABEL_KEYS = Object.freeze({
  overview: 'ui2.speakers.tab.overview',
  sound: 'ui2.speakers.tab.sound',
  display: 'ui2.speakers.tab.display',
  network: 'ui2.speakers.tab.network',
  keys: 'ui2.speakers.tab.keys',
  maintenance: 'ui2.speakers.tab.maintenance',
});

// The area's own row of tabs, in order: the settings of the speaker you
// control (the area opens here), Groups, Add speaker. The list of every
// speaker has no tab: it belongs to the first (SUBNAV_PARENT) and opens from
// the area head's "All speakers" button and from the links that lead to one
// speaker's card.
export const SUBNAV = Object.freeze([
  Object.freeze({ route: 'speaker', labelKey: 'ui2.speakers.settings' }),
  Object.freeze({ route: 'groups', labelKey: 'ui2.speakers.groups' }),
  Object.freeze({ route: 'add', labelKey: 'ui2.speakers.add' }),
]);

// The route the Speakers entry opens: the speaker you control, or the list
// when there is none to open (none found yet, only Bose originals).
export function homeRoute(currentBox) {
  return currentBox && currentBox.host && currentBox.kind !== 'stock' ? 'speaker' : 'list';
}

// subnavIds are the ids of one place's tab, its two lines and the view it
// opens (its tab panel).
export function subnavIds(route) {
  return {
    tab: `ui2SpkSub-${route}`,
    name: `ui2SpkSubName-${route}`,
    state: `ui2SpkSubState-${route}`,
    view: ROUTE_VIEW[route] ? `view-${ROUTE_VIEW[route]}` : '',
  };
}

// SUBNAV_PARENT is the tab a route without one of its own belongs to: the
// list is where another speaker's settings are chosen, so the settings tab
// stays selected there and one click leads back to the speaker you control.
export const SUBNAV_PARENT = Object.freeze({ list: 'speaker' });

// subnavSelected is whether a place of the row is the selected tab on a
// route: its own route, or a child route (the list under the settings).
export function subnavSelected(place, route) {
  if (!place || !route) return false;
  return place === route || SUBNAV_PARENT[route] === place;
}

// subnavStatus is the short line under a tab's name: the name of the speaker
// whose settings the first tab opens (o.name), and under Groups the count its
// badge used to show (main.js updateMultiroomTabBadge, o.n and o.stored).
// { key, n, text, tone }; key and text '' for no line. A group count made up
// only of saved groups that are not formed right now says so.
export function subnavStatus(route, o = {}) {
  const none = { key: '', n: 0, text: '', tone: 'muted' };
  if (route === 'speaker') return o.name ? { ...none, text: String(o.name) } : none;
  const n = Math.max(0, Number(o.n) || 0);
  if (route === 'groups' && n) {
    return { key: o.stored ? 'ui2.speakers.groupsSaved' : 'ui2.speakers.groupsActive', n, text: '', tone: 'muted' };
  }
  return none;
}

// routeOfView is the Speakers route a view belongs to, or '' outside the area.
export function routeOfView(view) {
  for (const r of SPEAKER_ROUTES) if (ROUTE_VIEW[r] === view) return r;
  return '';
}

export function inSpeakersArea(view) {
  return routeOfView(view) !== '';
}

// normalizeTab keeps a tab name to one of the six, the first by default.
export function normalizeTab(tab) {
  return SPEAKER_TABS.includes(tab) ? tab : SPEAKER_TABS[0];
}

// TAB_FALLBACK: a tab a speaker can be without, and the tab its sections and
// the links to it go to instead. A speaker without a display keeps what the
// classic layout showed it under Sound: the clock section's "not supported"
// note (#299), and a track setting that was switched on before stays where it
// can be switched off again (the agent keeps offering it then).
export const TAB_FALLBACK = Object.freeze({ display: 'sound' });

// speakerTabs is the tabs box shows, in order: all six, without Display on a
// model that has no display at all (boxstate.js modelWithoutDisplay: the
// SoundTouch 10, the Wireless Link Adapter, the SA-4 and SA-5), and without
// Keys and alarms on a Pi speaker (boxstate.js boxIsPi), which has no keys.
// The Wave keeps Display: its segment display shows the clock. No speaker
// yet: all six (the frame is built before one is chosen).
export function speakerTabs(box) {
  if (!box) return SPEAKER_TABS;
  const off = [];
  if (modelWithoutDisplay(box.model)) off.push('display');
  if (boxIsPi(box)) off.push('keys');
  return off.length ? SPEAKER_TABS.filter((t) => !off.includes(t)) : SPEAKER_TABS;
}

// tabIn is the tab to open for a tab asked for (a click, a link, the tab
// that stays open while the sidebar moves the page to another speaker) when
// only tabs are offered: the tab itself, its fallback, or the first tab.
export function tabIn(tab, tabs = SPEAKER_TABS) {
  const want = normalizeTab(tab);
  if (tabs.includes(want)) return want;
  const alt = TAB_FALLBACK[want];
  return alt && tabs.includes(alt) ? alt : tabs[0];
}

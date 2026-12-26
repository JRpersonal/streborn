// mobileapp.js: the invitation to the ST Reborn mobile app (discussion #1123).
//
// STR's own app for iPhone and Android goes through a public beta first, then
// into the stores. It is the most wanted wish of the community, so it gets a
// place nobody misses (Jens, 2026-12-20): its own tab "📱 App (Beta)" in both
// layouts, with the new-feature dot until it was opened once, and a one-time
// card on the Radio screen that, closed once, never comes back.
//
// Nothing shows until the beta is open. The switch and the links are a file on
// the website, read through the Go binding MobileBeta (package mobilebeta,
// checked there: https only, each link on its own store host). "off" hides the
// tab and the card; "beta" shows the two ways in, each as a button and a QR
// code to scan with the phone (a link not there yet says it follows shortly);
// "store" turns the tab into "📱 Get the app" with the store links and drops
// every beta word. The switch is the "mobileBeta" object in the website's
// api/update.json (streborn-website).
//
// The links are checked a second time here, against the same hosts, so a
// binding that ever handed over something else still could not put it on a
// button.
//
// No top-level access to localStorage or document: vitest imports this in Node.

import { t } from './i18n/index.js';
import { escapeHtml, escapeAttr } from './utils.js';
import { qrSvg } from './qr.js';
import './mobileapp.css';

export const CARD_CLOSED_KEYS = Object.freeze({
  beta: 'str.mobileAppCardClosed.beta',
  store: 'str.mobileAppCardClosed.store',
});

// The new-feature dot (main.js NEW_FEATURES) uses this id for the tab.
export const MOBILE_APP_FEATURE_ID = '2026-12-mobile-app';
export const MOBILE_APP_VIEW = 'mobileapp';

const HOSTS = Object.freeze({
  ios: 'testflight.apple.com',
  androidGroup: 'groups.google.com',
  androidOptIn: 'play.google.com',
  feedback: 'github.com',
  iosStore: 'apps.apple.com',
  androidStore: 'play.google.com',
});

// Apple's own app for test versions: every iPhone needs it before the
// invitation opens, so it gets a button and a code too.
export const TESTFLIGHT_APP = 'https://apps.apple.com/app/testflight/id899247664';

function okLink(field, raw) {
  if (typeof raw !== 'string' || !raw) return '';
  let u;
  try { u = new URL(raw); } catch (_) { return ''; }
  if (u.protocol !== 'https:' || u.username || u.password || u.port) return '';
  if (u.hostname.toLowerCase() !== HOSTS[field]) return '';
  if (field === 'feedback' && !(u.pathname === '/JRpersonal/streborn' || u.pathname.startsWith('/JRpersonal/streborn/'))) return '';
  return u.href;
}

export const DEFAULT_FEEDBACK = 'https://github.com/JRpersonal/streborn/discussions';

// normalizeMobileBeta turns whatever the binding answered into
// { state, ios, androidGroup, androidOptIn, feedback, iosStore, androidStore },
// with state 'off' unless the switch says 'beta' or 'store'. A link that is
// missing or not a real store link is '' and its step shows "The link follows
// shortly" instead of a button; feedback without a thread goes to the
// Discussions.
export function normalizeMobileBeta(raw) {
  const off = { state: 'off', ios: '', androidGroup: '', androidOptIn: '', feedback: '', iosStore: '', androidStore: '' };
  if (!raw || typeof raw !== 'object') return off;
  const c = { ...off, state: String(raw.state || '').toLowerCase() };
  for (const f of Object.keys(HOSTS)) c[f] = okLink(f, raw[f]);
  if (c.state === 'beta') {
    c.iosStore = ''; c.androidStore = '';
  } else if (c.state === 'store') {
    c.ios = ''; c.androidGroup = ''; c.androidOptIn = '';
  } else {
    return off;
  }
  if (!c.feedback) c.feedback = DEFAULT_FEEDBACK;
  return c;
}

export function isOpen(cfg) {
  return !!cfg && (cfg.state === 'beta' || cfg.state === 'store');
}

// mobileAppTabLabel names the tab for the state.
export function mobileAppTabLabel(cfg) {
  return t(cfg && cfg.state === 'store' ? 'mobileApp.tabStore' : 'mobileApp.tab');
}

// stepText is a label without its leading "1. ": the badge shows the number.
export function stepText(label) {
  return String(label).replace(/^\s*\d+\s*[.)]\s*/, '');
}

// stepBlock is one step as a column: number, code, button. The last step is
// the one that brings the app, so its button carries the colour.
function stepBlock(url, label, n, primary) {
  const text = stepText(label);
  let svg = '';
  try { svg = qrSvg(url, t('mobileApp.qrLabel', { what: text })); } catch (_) { /* the button still works */ }
  return '<li class="mapp-step">'
    + (n ? `<span class="mapp-num" aria-hidden="true">${n}</span>` : '')
    + (svg ? `<div class="mapp-qr">${svg}</div>` : '')
    + `<button type="button" class="btn ${primary ? 'btn-primary' : 'btn-secondary'} u-btn ${primary ? 'u-btn--primary' : 'u-btn--secondary'} mapp-btn" data-mapp-url="${escapeAttr(url)}">${escapeHtml(text)}</button>`
    + '</li>';
}

// The oldest phone systems the app installs on. The mobile project sets them
// (IPHONEOS_DEPLOYMENT_TARGET and Flutter's minSdk 24), so change both together. The
// beta comes through TestFlight, which itself needs iOS 16.
export const MIN_IOS = 'iOS 15+';
export const MIN_IOS_BETA = 'iOS 16+';
export const MIN_ANDROID = 'Android 7+';

// platformSection is one way in: a heading, what to do, and one column per
// link. A link that is not there yet keeps the text and says it follows
// shortly.
function platformSection(cls, title, min, steps, links, extra = '', soonText = t('mobileApp.linkSoon')) {
  const blocks = links
    .map((l, i) => (l.url ? stepBlock(l.url, l.label, links.length > 1 ? i + 1 : 0, i === links.length - 1) : ''))
    .join('');
  const soon = links.some((l) => !l.url) ? `<p class="mapp-soon">${escapeHtml(soonText)}</p>` : '';
  return `<section class="mapp-sec ${cls}">`
    + `<h3 class="mapp-sec-title">${escapeHtml(title)} <span class="mapp-min">${escapeHtml(min)}</span></h3>`
    + `<p class="mapp-steps">${escapeHtml(steps)}</p>`
    + (blocks ? `<ol class="mapp-stepcols">${blocks}</ol>` : '')
    + soon
    + extra
    + '</section>';
}

// mobileAppViewHTML is the whole tab. '' when the switch is off.
export function mobileAppViewHTML(cfg) {
  if (!isOpen(cfg)) return '';
  const store = cfg.state === 'store';
  const secs = [];
  if (store) {
    secs.push(platformSection('mapp-ios', t('mobileApp.iphone'), MIN_IOS, t('mobileApp.storeIphoneSteps'), [{ url: cfg.iosStore, label: t('mobileApp.appStoreBtn') }]));
    secs.push(platformSection('mapp-android', t('mobileApp.android'), MIN_ANDROID, t('mobileApp.storeAndroidSteps'), [{ url: cfg.androidStore, label: t('mobileApp.playBtn') }]));
  } else {
    secs.push(platformSection('mapp-ios', t('mobileApp.iphone'), MIN_IOS_BETA, t('mobileApp.iphoneSteps'), [
      { url: TESTFLIGHT_APP, label: t('mobileApp.testflightBtn') },
      { url: cfg.ios, label: t('mobileApp.iphoneBtn') },
    ], '', t('mobileApp.iphoneSoon')));
    secs.push(platformSection('mapp-android', t('mobileApp.android'), MIN_ANDROID, t('mobileApp.androidSteps'), [
      { url: cfg.androidGroup, label: t('mobileApp.androidGroupBtn') },
      { url: cfg.androidOptIn, label: t('mobileApp.androidOptInBtn') },
    ], `<p class="mapp-stay">${escapeHtml(t('mobileApp.androidStay'))}</p>`));
  }
  const feedback = cfg.feedback
    ? `<p class="mapp-feedback"><a href="#" class="footer-link" data-mapp-url="${escapeAttr(cfg.feedback)}">${escapeHtml(t('mobileApp.feedback'))}</a></p>`
    : '';
  return '<div class="mapp">'
    + '<div class="mapp-head">'
    + `<h2 class="mapp-title">${escapeHtml(t('mobileApp.title'))}</h2>`
    + `<p class="mapp-lead">${escapeHtml(t(store ? 'mobileApp.storeIntro' : 'mobileApp.intro'))}</p>`
    + `<p class="mapp-needs">${escapeHtml(t('mobileApp.needs'))}</p>`
    + '</div>'
    + `<p class="mapp-qrhint">${escapeHtml(t('mobileApp.qrHint'))}</p>`
    + `<div class="mapp-secs">${secs.join('')}</div>`
    + feedback
    + '</div>';
}

// mobileAppCardHTML is the one-time card on the Radio screen.
export function mobileAppCardHTML(cfg) {
  if (!isOpen(cfg)) return '';
  const store = cfg.state === 'store';
  return `<div class="app-update-text"><span class="app-update-icon" aria-hidden="true">&#128241;</span><span><b>${escapeHtml(t(store ? 'mobileApp.cardStore' : 'mobileApp.cardBeta'))}</b></span></div>`
    + `<button type="button" class="btn btn-primary app-update-btn" data-mapp-card="open">${escapeHtml(t(store ? 'mobileApp.cardOpenStore' : 'mobileApp.cardOpen'))}</button>`
    + `<button type="button" class="banner-close" data-mapp-card="close" aria-label="${escapeAttr(t('banner.dismiss'))}" title="${escapeAttr(t('banner.dismiss'))}">&times;</button>`;
}

// cardWanted decides whether the card shows: open switch, the Radio screen,
// and not closed before for this state.
export function cardWanted(cfg, view, closed) {
  return isOpen(cfg) && view === 'box' && !closed;
}

function store() {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch (_) {
    return null;
  }
}

// cardClosed reports whether the card for a state was closed. A store that
// cannot be read counts as closed: a card that could never be closed for good
// would come back on every start.
export function cardClosed(state) {
  const key = CARD_CLOSED_KEYS[state];
  if (!key) return true;
  const s = store();
  if (!s) return true;
  try { return s.getItem(key) === '1'; } catch (_) { return true; }
}

export function closeCard(state) {
  const key = CARD_CLOSED_KEYS[state];
  const s = store();
  if (!key || !s) return;
  try { s.setItem(key, '1'); } catch (_) { /* nothing to keep it in */ }
}

// --- DOM ---------------------------------------------------------------------

let cfg = normalizeMobileBeta(null);
let currentView = 'box';
let wiring = null;

export function mobileAppConfig() { return cfg; }

// applyTabs shows or hides every tab for the view (classic and UI 2.0) and
// names it for the state.
function applyTabs() {
  if (typeof document === 'undefined') return;
  const open = isOpen(cfg);
  document.querySelectorAll(`[data-view="${MOBILE_APP_VIEW}"].tab-btn, [data-view="${MOBILE_APP_VIEW}"].ui2-nav-item`).forEach((btn) => {
    btn.hidden = !open;
    const label = btn.querySelector('.mapp-tab-text') || btn.querySelector('.ui2-nav-text');
    if (label) label.textContent = mobileAppTabLabel(cfg);
  });
}

function paintView() {
  if (typeof document === 'undefined') return;
  const el = document.getElementById(`view-${MOBILE_APP_VIEW}`);
  if (!el) return;
  el.innerHTML = mobileAppViewHTML(cfg);
}

function paintCard() {
  if (typeof document === 'undefined') return;
  const el = document.getElementById('mobileAppCard');
  if (!el) return;
  const show = cardWanted(cfg, currentView, cardClosed(cfg.state));
  if (!show) {
    el.classList.add('hidden');
    el.innerHTML = '';
    return;
  }
  el.setAttribute('role', 'region');
  el.setAttribute('aria-label', t('mobileApp.title'));
  el.innerHTML = mobileAppCardHTML(cfg);
  el.classList.remove('hidden');
}

// syncMobileApp follows a view switch: paints the tab when it opens, shows the
// card only on the Radio screen. If the switch went off while the tab was open,
// the caller's view stays, empty; the next switch leaves it.
export function syncMobileApp(view) {
  currentView = view;
  if (view === MOBILE_APP_VIEW) paintView();
  paintCard();
}

// setMobileBeta applies a (new) answer of the switch. Exported for tests and
// the e2e harness.
export function setMobileBeta(raw) {
  cfg = normalizeMobileBeta(raw);
  applyTabs();
  if (currentView === MOBILE_APP_VIEW) paintView();
  paintCard();
  if (wiring && typeof wiring.onChange === 'function') wiring.onChange(cfg);
}

// mountMobileApp wires the clicks once and reads the switch now and every six
// hours (the binding keeps its own cache, so this is cheap).
//   fetchConfig(): Promise of the binding's map
//   openUrl(url):  open a link in the system browser
//   switchView(v): go to a view
//   onChange(cfg): after every new answer (repaints the new-feature dots)
export function mountMobileApp({ fetchConfig, openUrl, switchView, onChange } = {}) {
  if (typeof document === 'undefined') return;
  wiring = { fetchConfig, openUrl, switchView, onChange };
  applyTabs();
  const onClick = (e) => {
    const link = e.target.closest('[data-mapp-url]');
    if (link) {
      e.preventDefault();
      if (typeof openUrl === 'function') openUrl(link.dataset.mappUrl);
      return;
    }
    const act = e.target.closest('[data-mapp-card]');
    if (!act) return;
    e.preventDefault();
    const state = cfg.state;
    closeCard(state);
    paintCard();
    if (act.dataset.mappCard === 'open' && typeof switchView === 'function') switchView(MOBILE_APP_VIEW);
  };
  const view = document.getElementById(`view-${MOBILE_APP_VIEW}`);
  if (view) view.addEventListener('click', onClick);
  const card = document.getElementById('mobileAppCard');
  if (card) card.addEventListener('click', onClick);
  const read = () => {
    if (typeof fetchConfig !== 'function') return;
    Promise.resolve()
      .then(() => fetchConfig())
      .then((raw) => setMobileBeta(raw))
      .catch(() => { /* off stays off */ });
  };
  read();
  setInterval(read, 6 * 60 * 60 * 1000);
}

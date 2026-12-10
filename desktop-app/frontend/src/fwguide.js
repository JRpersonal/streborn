// The firmware update guide: ONE set of steps, rendered on every screen that
// says a speaker's Bose firmware is too old for STR (the stick wait, the
// install result screens, and the firmware row in the speaker settings).
//
// Why it exists. An ST20 owner on firmware 5.2.0 (2026-10-10) was told to use
// "Bose's USB update tool" from btu.bose.com, to write the firmware to another
// stick, and to look in a settings section a stock speaker can never open.
// None of that is Bose's procedure. Bose's own support articles ("Updating the
// software or firmware of your product", one per model) say: download the update
// file and do not rename it, put the speaker into setup mode, join its own Wi-Fi
// network, open http://192.168.1.1:17008/update.html (some articles print
// http://192.0.2.1:17008/update.html), Choose File, Upload, wait for the
// restart. A USB cable to the computer with http://203.0.113.1:17008/update.html
// is Bose's second route. That is what this guide says, with the setup-mode
// buttons only where a Bose article for that model names them.
//
// The download button opens the exact file on Bose's own host
// (downloads.bose.com). STR never mirrors or redistributes a firmware image:
// GetFirmwareGuide in the Go backend reads Bose's catalogue and returns links.
//
// Since 2026-12-10 the guide leads through three ways in a fixed order: Bose's
// SoundTouch app first (fwcommon.js boseAppHtml), then over the network
// through the speaker's update page (Update now, the page on the home network,
// Bose's setup-network steps), and last, folded, a USB stick.
//
// Rendering decisions are pure functions (fwGuidePlan, firmwareGuideHtml) so
// they can be tested without a DOM; wireFirmwareGuides does the clicking and the
// one backend call, with the Wails functions passed in.
import { t } from './i18n/index.js';
import { escapeHtml } from './utils.js';
import { busyRefusalText } from './update/shared.js';
import { LATEST_BOSE_FIRMWARE, boseFwArticles, firmwareOlderThanLatest } from './firmware.js';
import { FW_ERR_CODES, FW_ERR_TOKEN, boseAppHtml, fwErrorText } from './fwcommon.js';
import {
  FIRMWARE_DOCS_URL,
  FIRMWARE_LADDER_URL,
  FIRMWARE_STALL_URL,
  LADDER_BELOW_MAJOR,
  firmwareLadderMount,
  isBatteryModel,
  powerOffKey,
  stepsNeeded,
  usbUpdateKey,
  usbUpdateUnconfirmed,
  wireFirmwareLadders,
} from './fwladder.js';

// The speaker's update page on its own setup network. Bose's articles disagree
// on the address: some print 192.168.1.1 (SoundTouch 20, Portable, 30 Series
// II, Wave), others 192.0.2.1 (SoundTouch 10, 30 Series III, SA-5, 300,
// Wireless Link). 192.168.1.1 is the one STR has seen on every setup network so
// far (SetupAPHost in setup_ap_probe.go), so it comes first and the other is
// offered as the second try.
export const UPDATE_PAGE = 'http://192.168.1.1:17008/update.html';
export const UPDATE_PAGE_ALT = 'http://192.0.2.1:17008/update.html';
// Bose's USB cable route: the address only answers once the speaker is
// connected to the computer by USB.
export const UPDATE_PAGE_USB = 'http://203.0.113.1:17008/update.html';
// Last resort for a model that has neither a matched file nor an article.
export const BOSE_SUPPORT_URL = 'https://support.bose.com/';

// lanUpdatePage is the update page of a speaker the app reaches on the home
// network: its own address, port 80. A stock SoundTouch 10 on 22.0.3 serves the
// page there and not on :17008 (#2439), and on 27.0.6 port 80 serves the same
// page as :17008, so it is the first thing to try by hand, before any setup
// mode. '' for no host or one that is not a plain host name or address.
export function lanUpdatePage(host) {
  const h = String(host || '').trim();
  if (!h || !/^[A-Za-z0-9.:\-[\]]+$/.test(h)) return '';
  const bracketed = h.includes(':') && !h.startsWith('[') ? `[${h}]` : h;
  return `http://${bracketed}/update.html`;
}

// The coded flash errors and their translation live in fwcommon.js, shared
// with the ladder; re-exported here for the screens that import the guide.
export { FW_ERR_TOKEN, FW_ERR_CODES, fwErrorText };

// The stick route by hand, in the firmware guide.
const STICK_ROUTE_DOCS_URL = `${FIRMWARE_DOCS_URL}#5-route-c-usb-stick`;

// setupModeKey picks the setup-mode instruction for a model. Each specific one
// is quoted from Bose's update article for that model; everything else gets the
// generic sentence rather than invented buttons.
//   2 + Volume minus: SoundTouch 10, 20 (Series II and III), 30 (Series II and
//     III), Portable
//   SA-5: Control button about 3 seconds
//   SoundTouch 300: SoundTouch on the remote, then hold 9
//   Wave SoundTouch (and Series IV): Control on the back of the pedestal, 3 s
//   Wireless Link adapter: the button on the back, about 10 seconds
export function setupModeKey(model) {
  const m = String(model || '').trim().toLowerCase();
  if (['soundtouch 10', 'soundtouch 20', 'soundtouch 30', 'soundtouch portable'].includes(m)) {
    return 'fwGuide.setupTwoVol';
  }
  if (m === 'soundtouch sa-5') return 'fwGuide.setupSa5';
  if (m === 'soundtouch 300') return 'fwGuide.setupSt300';
  if (m === 'wave soundtouch' || m.startsWith('wave soundtouch ')) return 'fwGuide.setupWave';
  if (m.includes('wireless link')) return 'fwGuide.setupLink';
  return 'fwGuide.setupGeneric';
}

// firmwareGuideNeeded is the one gate: a firmware we can read and that is older
// than Bose's last one. An unreadable version gets no guide, because telling an
// owner to reflash a speaker on the strength of a missing field is worse than
// saying nothing.
export function firmwareGuideNeeded(current) {
  return !!current && firmwareOlderThanLatest(current);
}

// fwGuidePlan is every decision the guide makes, as data.
//   ident: { model, moduleType, variant, current, context }
//   guide: the backend's FirmwareGuide, or null while it is being looked up
export function fwGuidePlan(ident, guide) {
  const id = ident || {};
  const files = guide && Array.isArray(guide.files) ? guide.files.filter(f => f && f.url) : null;
  let download = 'loading';
  if (files) download = files.length === 0 ? 'none' : (files.length === 1 ? 'one' : 'two');
  const direct = directJumpOK(id.current);
  return {
    current: shortVersion(id.current) || '?',
    required: (guide && guide.required) || LATEST_BOSE_FIRMWARE,
    download,
    files: files || [],
    setupKey: setupModeKey(id.model),
    articles: boseFwArticles(String(id.model || '').trim()),
    afterKey: id.context === 'settings' ? 'fwGuide.afterInstalled' : 'fwGuide.after',
    // The Portable's battery cannot be removed, so pulling the plug does not
    // restart it: it is switched off and on with its power button instead.
    emptyBarKey: isBatteryModel(id.model) ? 'fwGuide.emptyBarBattery' : 'fwGuide.emptyBar',
    // direct: Bose's last file may go on in one step. Below 15 it may not
    // (docs/FIRMWARE-UPDATE.md, section 2: the bar stays empty, or the
    // speaker restarts in a loop), so the guide shows no steps for it.
    direct,
    // The app can do the update itself for a speaker it reaches on the home
    // network and whose file is known for certain (FlashBoseFirmware).
    auto: direct && !!String(id.host || '').trim() && download === 'one',
    // lanPage: the speaker's own update page on the home network, offered by
    // hand before the setup-network route ('' without a host).
    lanPage: lanUpdatePage(id.host),
    // inLadder: the guide is the firmware ladder's last step. Its stick route
    // is then the ladder's own "prepare the stick", not the steps by hand.
    inLadder: !!id.inLadder,
    // app: Bose's SoundTouch app is shown as the first way. Not again inside a
    // ladder that is already under way.
    app: !id.noApp,
  };
}

// directJumpOK mirrors bosefw.DirectJumpOK: from 15 on, or when the version
// cannot be read (no evidence is no reason to block).
export function directJumpOK(current) {
  const m = String(current || '').trim().match(/^(\d+)\./);
  return !m || parseInt(m[1], 10) >= LADDER_BELOW_MAJOR;
}

function shortVersion(v) {
  const m = String(v || '').match(/^(\d+\.\d+\.\d+)/);
  return m ? m[1] : String(v || '').trim();
}

function btn(label, url, extraClass) {
  return `<a href="#" class="btn btn-mini ${extraClass || ''}" data-fwopen="${escapeHtml(url)}">${escapeHtml(label)}</a>`;
}

function addressRow(url) {
  return `<div class="fw-guide-addr"><code>${escapeHtml(url)}</code> `
    + `<button type="button" class="btn btn-mini" data-fwcopy="${escapeHtml(url)}">${escapeHtml(t('common.copy'))}</button> `
    + `<a href="#" class="btn btn-mini" data-fwopen="${escapeHtml(url)}">${escapeHtml(t('fwGuide.open'))}</a></div>`;
}

function downloadHtml(plan) {
  const p = (s) => `<div class="fw-guide-dl">${s}</div>`;
  switch (plan.download) {
    case 'loading':
      return p(`<span class="muted small">${escapeHtml(t('fwGuide.loading'))}</span>`);
    case 'one':
      return p(btn(t('fwGuide.downloadBtn'), plan.files[0].url, 'btn-primary fw-guide-download'));
    case 'two':
      return p(btn(t('fwGuide.downloadOlder'), plan.files[0].url, 'btn-primary fw-guide-download') + ' '
        + btn(t('fwGuide.downloadNewer'), plan.files[1].url, 'fw-guide-download'))
        + `<div class="muted small">${escapeHtml(t('fwGuide.twoFiles'))}</div>`;
    default:
      if (plan.articles.length) {
        return `<div class="muted small">${escapeHtml(t('fwGuide.noFile'))}</div>`;
      }
      return `<div class="muted small">${escapeHtml(t('fwGuide.noFileNoArticle'))}</div>`
        + p(btn(t('fwGuide.supportBtn'), BOSE_SUPPORT_URL, ''));
  }
}

// fwFlashStatus turns one "firmware:progress" event (or the final result or
// error, as { phase: 'done', version } / { phase: 'error', error }) into the
// line shown under the update button.
export function fwFlashStatus(p) {
  const e = p || {};
  const pct = typeof e.pct === 'number' && e.pct >= 0 ? e.pct : null;
  switch (e.phase) {
    case 'verify': return t('fwGuide.autoVerify');
    case 'download': return pct === null ? t('fwGuide.autoDownload', { pct: '' }).trim() : t('fwGuide.autoDownload', { pct: `${pct} %` });
    case 'upload': return pct === null ? t('fwGuide.autoUpload', { pct: '' }).trim() : t('fwGuide.autoUpload', { pct: `${pct} %` });
    case 'install': return t('fwGuide.autoInstall');
    case 'done': return t('fwGuide.autoDone', { version: e.version || '?' });
    case 'error':
      // A flash the one-write-per-speaker guard turned away did not fail: an
      // install, update or removal is still running on the speaker. The plain
      // "still busy" sentence, not the raw STR_BUSY error in a failure line.
      return busyRefusalText(e.error, e.name) || t('fwGuide.autoFailed', { error: fwErrorText(e.error) });
    default: return t('fwGuide.autoStarting');
  }
}

function autoHtml(plan) {
  if (!plan.auto) return '';
  return '<div class="fw-guide-auto">'
    + `<div>${escapeHtml(t('fwGuide.autoIntro'))}</div>`
    + `<div class="fw-guide-dl"><button type="button" class="btn btn-mini btn-primary" data-fwflash="1">${escapeHtml(t('fwGuide.autoBtn'))}</button></div>`
    + '<div class="fw-guide-autostatus small" aria-live="polite"></div>'
    + `<div class="muted small">${escapeHtml(t('fwGuide.manualIntro'))}</div>`
    + '</div>';
}

// lanHtml offers the speaker's own update page on the home network as the
// first route by hand: no setup mode, no change of network. The numbered
// steps below stay the fallback for when it does not open.
function lanHtml(plan) {
  if (!plan.lanPage) return '';
  return '<div class="fw-guide-lan">'
    + `<div>${escapeHtml(t('fwGuide.lanIntro'))}</div>`
    + addressRow(plan.lanPage)
    + `<div class="muted small">${escapeHtml(t('fwGuide.lanHint'))}</div>`
    + '</div>';
}

// tooOldHtml is the guide for a speaker below 15: no download, no update
// button, no steps for the one jump, only why and where the steps are. The
// ladder (fwladder.js) normally takes such a speaker; this is what shows when
// its plan could not be loaded.
function tooOldHtml(plan) {
  return `<b>${escapeHtml(t('fwGuide.title'))}</b>`
    + `<div>${escapeHtml(t('fwGuide.versions', { current: plan.current, required: plan.required }))}</div>`
    + (plan.app ? boseAppHtml() : '')
    + `<div class="fw-ladder-warn" data-fwnote="too-old">${escapeHtml(t('fwGuide.tooOld'))}</div>`
    + `<div class="fw-guide-dl">${btn(t('fwLadder.docs'), FIRMWARE_LADDER_URL, 'btn-primary')}</div>`;
}

// stickHtml is the last way, folded: a USB stick. Inside the ladder it is the
// ladder's own stick preparation for Bose's file; on its own it is the stick
// by hand with the file from the download step and the button steps for the
// model (the ladder's own sentences, docs/FIRMWARE-UPDATE.md, section 5).
function stickHtml(plan, ident) {
  const model = (ident && ident.model) || '';
  let body;
  if (plan.inLadder) {
    body = `<div class="muted small">${escapeHtml(t('fwGuide.stickByApp'))}</div>`
      + `<div class="fw-guide-dl"><button type="button" class="btn btn-mini" data-ladder="final-stick">${escapeHtml(t('fwLadder.prepTitle'))}</button></div>`;
  } else {
    body = '<ol class="fw-guide-stick-steps">'
      + `<li>${escapeHtml(t('fwGuide.stickFile'))}</li>`
      + `<li>${escapeHtml(t(powerOffKey(model)))}</li>`
      + `<li>${escapeHtml(t('fwLadder.c2'))}</li>`
      + `<li>${escapeHtml(t(usbUpdateKey(model)))}`
      + (usbUpdateUnconfirmed(model) ? `<div class="muted small">${escapeHtml(t('fwLadder.c3Unconfirmed'))}</div>` : '')
      + '</li>'
      + `<li>${escapeHtml(t('fwLadder.c4'))}</li>`
      + `<li>${escapeHtml(t('fwLadder.c5'))}</li>`
      + '</ol>'
      + `<div class="fw-ladder-warn">${escapeHtml(t('fwLadder.w2'))}</div>`
      + `<div class="fw-guide-dl">${btn(t('fwLadder.docs'), STICK_ROUTE_DOCS_URL, '')}</div>`;
  }
  return '<details class="fw-guide-route fw-guide-stick" data-fwroute="stick">'
    + `<summary><b>${escapeHtml(t('fwGuide.r3Sum'))}</b></summary>`
    + body
    + '</details>';
}

// firmwareGuideHtml renders the guide body for a plan: the three ways in the
// maintainer's order. First Bose's SoundTouch app; then over the network
// through the speaker's own update page (ST Reborn's Update now, the page on
// the home network by hand, or Bose's setup-network steps); last, folded, a
// USB stick.
export function firmwareGuideHtml(ident, guide) {
  const plan = fwGuidePlan(ident, guide);
  if (!plan.direct) return tooOldHtml(plan);
  const articles = plan.articles.map(([series, url]) =>
    btn(series ? `${t('fw.boseGuideLink')} (${series})` : t('fw.boseGuideLink'), url, 'fw-guide-link')).join(' ');
  return `<b>${escapeHtml(t('fwGuide.title'))}</b>`
    + `<div>${escapeHtml(t('fwGuide.versions', { current: plan.current, required: plan.required }))}</div>`
    + (plan.app ? boseAppHtml() : '')
    + '<div class="fw-guide-route fw-guide-net" data-fwroute="network">'
    + `<div><b>${escapeHtml(t(plan.app ? 'fwGuide.r2Title' : 'fwGuide.r2TitleFirst'))}</b></div>`
    + autoHtml(plan)
    + lanHtml(plan)
    + '<ol class="fw-guide-steps">'
    + `<li>${escapeHtml(t('fwGuide.step1'))}${downloadHtml(plan)}</li>`
    + `<li>${escapeHtml(t(plan.setupKey))}</li>`
    + `<li>${escapeHtml(t('fwGuide.step3'))}</li>`
    + `<li>${escapeHtml(t('fwGuide.step4'))}${addressRow(UPDATE_PAGE)}`
    + `<div class="muted small">${escapeHtml(t('fwGuide.step4Alt', { url: UPDATE_PAGE_ALT }))}</div></li>`
    + `<li>${escapeHtml(t('fwGuide.step5'))}</li>`
    + '</ol>'
    // An empty bar means the speaker did not take the file; the documented
    // way round is a smaller in-between update first.
    + `<div class="muted small fw-guide-emptybar">${escapeHtml(t(plan.emptyBarKey))} `
    + `<a href="#" class="link" data-fwopen="${escapeHtml(FIRMWARE_STALL_URL)}">${escapeHtml(t('fwLadder.docs'))}</a></div>`
    + `<div>${escapeHtml(t(plan.afterKey))}</div>`
    + `<div class="muted small fw-guide-usb">${escapeHtml(t('fwGuide.usb', { url: UPDATE_PAGE_USB }))}</div>`
    + '</div>'
    + stickHtml(plan, ident)
    + (articles ? `<p>${articles}</p>` : '');
}

// Answers from the backend, per speaker identity, for this session. The stick
// wait re-renders its status every few seconds; without this the guide would
// flash back to "looking up" each time.
const guideCache = new Map();

function identKey(id) {
  return [id.model, id.moduleType, id.variant, id.current].map(v => String(v || '')).join('|');
}

// A running update per speaker, so a guide that is redrawn mid-update (the
// stick wait re-renders every few seconds) picks the progress up again
// instead of offering the button a second time.
const flashes = new Map();
const flashWatchers = new Set();

// fwGuideFlash is the guide's update for a speaker, { phase, text } or null.
// watchFwGuideFlash(cb) calls cb(host, { phase, text }) on every change of it
// and returns the unsubscribe. The UI 2.0 setup wizard's check step uses both:
// an update started from a guide's own "Update now" holds the step the same
// as one the step started itself.
export function fwGuideFlash(host) {
  const st = host && flashes.get(host);
  return st ? { phase: st.phase, text: st.text } : null;
}

export function watchFwGuideFlash(cb) {
  if (typeof cb !== 'function') return () => {};
  flashWatchers.add(cb);
  return () => { flashWatchers.delete(cb); };
}

// firmwareGuideMount is the placeholder a view puts into its HTML. It renders
// the guide at once (download step "looking up") and wireFirmwareGuides fills in
// Bose's link. A speaker whose firmware is too old for the single jump (below
// 15, any model) gets the firmware ladder (fwladder.js) instead: the checked
// stick ladder, the documented route as a list, or "no known path yet", as the
// backend plans it. The ladder shows this same guide again for its last step.
export function firmwareGuideMount(ident) {
  if (stepsNeeded(ident)) return firmwareLadderMount(ident, plainGuideMount);
  return plainGuideMount(ident);
}

// plainGuideMount is the single-step guide, never the ladder.
export function plainGuideMount(ident) {
  const id = {
    model: (ident && ident.model) || '',
    moduleType: (ident && ident.moduleType) || '',
    variant: (ident && ident.variant) || '',
    current: (ident && ident.current) || '',
    context: (ident && ident.context) || '',
    host: (ident && ident.host) || '',
  };
  if (ident && ident.inLadder) id.inLadder = true;
  if (ident && ident.noApp) id.noApp = true;
  const cached = guideCache.get(identKey(id)) || null;
  return `<div class="fw-guide" data-fwguide="${escapeHtml(JSON.stringify(id))}">${firmwareGuideHtml(id, cached)}</div>`;
}

// wireFirmwareGuides wires every guide under root.
//   deps.getGuide(model, moduleType, variant, current) -> Promise<FirmwareGuide>
//   deps.openURL(url), deps.copy(text) -> Promise
//   deps.flash(host, force) -> Promise<FirmwareFlashResult>   (optional)
//   deps.onProgress(cb) -> off()                               (optional)
//   deps.confirm(title, html, opts) -> Promise<boolean>        (optional)
//   deps.ladder: the firmware ladder's backend calls (fwladder.js) (optional)
export function wireFirmwareGuides(root, deps) {
  if (!root || !root.querySelectorAll) return;
  wireFirmwareLadders(root, deps, {
    guideMount: plainGuideMount,
    wireGuides: (el) => wireFirmwareGuides(el, { ...deps, ladder: null }),
  });
  root.querySelectorAll('.fw-guide[data-fwguide]').forEach((el) => {
    if (el.dataset.fwWired) return;
    el.dataset.fwWired = '1';
    el.addEventListener('click', (e) => {
      const open = e.target.closest('[data-fwopen]');
      if (open) {
        e.preventDefault();
        try { deps.openURL(open.dataset.fwopen); } catch {}
        return;
      }
      const flashBtn = e.target.closest('[data-fwflash]');
      if (flashBtn) {
        e.preventDefault();
        let fid;
        try { fid = JSON.parse(el.dataset.fwguide); } catch { return; }
        startFlash(el, fid, deps);
        return;
      }
      const copy = e.target.closest('[data-fwcopy]');
      if (copy) {
        e.preventDefault();
        Promise.resolve()
          .then(() => deps.copy(copy.dataset.fwcopy))
          .then(() => { copy.textContent = t('common.copied'); })
          .catch(() => {});
      }
    });
    let id;
    try { id = JSON.parse(el.dataset.fwguide); } catch { return; }
    showFlashState(el, id.host);
    const key = identKey(id);
    if (guideCache.has(key)) return;
    Promise.resolve()
      .then(() => deps.getGuide(id.model, id.moduleType, id.variant, id.current))
      .then((g) => {
        guideCache.set(key, g || { files: [] });
        if (el.isConnected !== false) {
          el.innerHTML = firmwareGuideHtml(id, guideCache.get(key));
          showFlashState(el, id.host);
        }
      })
      .catch(() => {
        // Backend unreachable: no download link can be named, so the guide
        // falls back to Bose's article or support site.
        el.innerHTML = firmwareGuideHtml(id, { files: [] });
      });
  });
}

function showFlashState(el, host) {
  const st = host && flashes.get(host);
  if (!st || !el.querySelector) return;
  const line = el.querySelector('.fw-guide-autostatus');
  const b = el.querySelector('[data-fwflash]');
  if (line) {
    line.textContent = st.text;
    line.classList.toggle('setup-err', st.phase === 'error');
  }
  if (b) b.disabled = st.phase !== 'error' && st.phase !== 'done';
}

async function startFlash(el, id, deps) {
  if (!deps.flash || !id.host) return;
  const running = flashes.get(id.host);
  if (running && running.phase !== 'error' && running.phase !== 'done') return;
  if (deps.confirm) {
    const body = `<p>${escapeHtml(t('fwGuide.autoConfirmBody'))}</p>`
      + (isBatteryModel(id.model) ? `<p><b>${escapeHtml(t('fwGuide.autoConfirmBattery'))}</b></p>` : '');
    const ok = await deps.confirm(t('fwGuide.autoConfirmTitle'), body,
      { calm: true, confirmLabel: t('fwGuide.autoBtn'), confirmClass: 'btn btn-primary' });
    if (!ok) return;
  }
  const set = (p) => {
    const st = { phase: p.phase || 'start', text: fwFlashStatus(p) };
    flashes.set(id.host, st);
    for (const cb of [...flashWatchers]) {
      try { cb(id.host, { phase: st.phase, text: st.text }); } catch { /* a watcher's own problem */ }
    }
    if (typeof document === 'undefined' || !document.querySelectorAll) {
      showFlashState(el, id.host);
      return;
    }
    document.querySelectorAll('.fw-guide[data-fwguide]').forEach((g) => {
      let gid;
      try { gid = JSON.parse(g.dataset.fwguide); } catch { return; }
      if (gid.host === id.host) showFlashState(g, id.host);
    });
  };
  set({ phase: 'start' });
  const off = deps.onProgress ? deps.onProgress((p) => {
    if (p && p.host === id.host && p.phase && p.phase !== 'done') set(p);
  }) : null;
  try {
    const res = await deps.flash(id.host, false);
    set({ phase: 'done', version: res && res.after });
  } catch (err) {
    set({ phase: 'error', error: String((err && err.message) || err || ''), name: id.model || id.host });
  } finally {
    if (typeof off === 'function') off();
  }
}

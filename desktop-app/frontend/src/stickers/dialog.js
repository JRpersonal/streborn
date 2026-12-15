// stickers/dialog.js: the "Print stickers" dialog and its two ways in.
//
// One sheet for every STR speaker on the network: per speaker a sticker with
// what is on its keys and a QR code to its phone remote. The dialog shows the
// pages as they will print, lets the user say white or dark per speaker (the
// housing colour cannot be read from a speaker) and saves the PDF. Every
// speaker also gets a sticker for the back of its remote, always: there is
// no choice to make about it (Jens, 2026-11-23).
//
// The window paints the pages (draw.js) and Go writes the file
// (SaveStickerPDF); layout.js says where everything goes.

import { GetPresets, PhoneAddressFor, PhoneQR, ResolveStationLogo, SaveStickerPDF, StickerImage } from '../api.js';
import { t } from '../i18n/index.js';
import { state } from '../state.js';
import { escapeAttr, escapeHtml, friendlyErrorText } from '../utils.js';
import { collectSpeakers } from './collect.js';
import {
  checkSheet,
  chosenSpeakers,
  clearStale,
  finishHint,
  hintState,
  largeTextOn,
  printedRecord,
  rememberPrinted,
  setHousing,
  setLargeText,
  setStickerChosen,
  sheetHasTwice,
  stickersStale,
} from './data.js';
import { PRINT_DPI, drawPage, loadImages, makeMeasure, squeezeFor } from './draw.js';
import { layoutStickers } from './layout.js';

// The preview is the same drawing at a resolution a screen can use.
const PREVIEW_DPI = 110;

const PRINTER_ICON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><polyline points="6 9 6 2 18 2 18 9"></polyline><path d="M6 18H4a2 2 0 0 1-2-2v-5a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v5a2 2 0 0 1-2 2h-2"></path><rect x="6" y="14" width="12" height="8"></rect></svg>';

// Tolerates a missing document: the keys view calls in here from code that is
// also unit-tested without one.
const $ = (id) => (typeof document === 'undefined' ? null : document.getElementById(id));

// ---------- the button and the hint in the keys view ----------

// The ways into the dialog by the keys, each with its own out-of-date dot and
// hidden sentence, both filled by syncStickerEntry:
//   - #stickerPrintBtn, the entry in the "More key actions" menu
//     (views/music/keysmenu.js) where space is tight: under the keys in the
//     current layout, and at the end of the keys' head line on Radio in the
//     UI 2.0 preview (ui2radio.js). The menu button wears the same dot
//     (#keyActionsStaleDot), so the closed menu still says so;
//   - #kaeStickerBtn, a button of its own next to Transfer by the heading of
//     Speakers > Keys and alarms in the preview (shell2/speakers/keyeditor.js),
//     where there is room for both and no menu.
export const STICKER_MENU_ENTRY = 'stickerPrintBtn';
export const STICKER_EDITOR_BTN = 'kaeStickerBtn';
export const STICKER_ENTRIES = [
  { id: STICKER_MENU_ENTRY, dot: 'stickerStaleDot', text: 'stickerStaleText' },
  { id: STICKER_EDITOR_BTN, dot: 'kaeStickerStaleDot', text: 'kaeStickerStaleText' },
];

const stickerEntryInner = (e) => `${PRINTER_ICON} <span class="key-actions-label">${escapeHtml(t('stickers.btn'))}</span><span class="sticker-stale-dot hidden" id="${e.dot}" aria-hidden="true"></span><span class="visually-hidden" id="${e.text}"></span>`;

// stickerButtonHTML is the entry in the "More key actions" menu.
export function stickerButtonHTML() {
  const e = STICKER_ENTRIES[0];
  return `<button class="key-actions-item sticker-print-btn" id="${e.id}" type="button" role="menuitem" tabindex="-1" title="${escapeAttr(t('stickers.btnTitle'))}">${stickerEntryInner(e)}</button>`;
}

// stickerEditorButtonHTML is Print stickers as a button of its own, by the
// heading of Speakers > Keys and alarms in the UI 2.0 preview.
export function stickerEditorButtonHTML() {
  const e = STICKER_ENTRIES[1];
  return `<button class="btn btn-mini sticker-print-btn kae-sticker-btn" id="${e.id}" type="button" title="${escapeAttr(t('stickers.btnTitle'))}">${stickerEntryInner(e)}</button>`;
}

// stickerHintHTML is the one-time pointer to the feature, shown under the keys
// after the first preset the user saves.
export function stickerHintHTML() {
  return `<div class="sticker-hint hidden" id="stickerHint">
      <p>${escapeHtml(t('stickers.hint'))}</p>
      <button class="btn btn-mini" id="stickerHintOpen" type="button">${escapeHtml(t('stickers.btn'))}</button>
      <button class="btn btn-mini" id="stickerHintClose" type="button">${escapeHtml(t('common.close'))}</button>
    </div>`;
}

// syncStickerEntry brings the out-of-date marker of every way in by the keys
// that is on the page (the menu entry and its menu button, the key editor's
// button) and the hint in line with what is remembered. Called whenever the
// keys are drawn and whenever the key editor draws its button; wires each way
// in on first sight.
export function syncStickerEntry() {
  let stale = null;
  for (const e of STICKER_ENTRIES) {
    const btn = $(e.id);
    if (!btn) continue;
    if (!btn.dataset.wired) {
      btn.dataset.wired = '1';
      btn.onclick = () => { openStickerDialog(); };
    }
    if (stale === null) stale = stickersStale();
    const dot = $(e.dot);
    const text = $(e.text);
    if (dot) dot.classList.toggle('hidden', !stale);
    if (text) text.textContent = stale ? ` (${t('stickers.stale')})` : '';
    btn.title = stale ? t('stickers.stale') : t('stickers.btnTitle');
  }
  const menuDot = $('keyActionsStaleDot');
  if (menuDot) menuDot.classList.toggle('hidden', !(stale === null ? stickersStale() : stale));
  const hint = $('stickerHint');
  if (hint) {
    if (!hint.dataset.wired) {
      hint.dataset.wired = '1';
      $('stickerHintOpen').onclick = () => { openStickerDialog(); };
      $('stickerHintClose').onclick = () => { finishHint(); syncStickerEntry(); };
    }
    hint.classList.toggle('hidden', hintState() !== 'show');
  }
}

// ---------- the dialog ----------

export function stickerModalHTML() {
  return `<div class="modal hidden" id="stickerModal">
    <div class="modal-content sticker-modal" role="dialog" aria-modal="true" aria-labelledby="stickerTitle">
      <h3 id="stickerTitle">${escapeHtml(t('stickers.title'))}</h3>
      <p class="modal-sub">${escapeHtml(t('stickers.intro'))}</p>
      <p class="modal-sub hidden" id="stickerTwiceNote">${escapeHtml(t('stickers.twiceNote'))}</p>
      <label class="sticker-large" title="${escapeAttr(t('stickers.largeTitle'))}"><input type="checkbox" id="stickerLarge"> ${escapeHtml(t('stickers.large'))}</label>
      <div class="sticker-speakers" id="stickerSpeakers"></div>
      <div class="sticker-skipped-list" id="stickerSkipped"></div>
      <p class="sticker-status" id="stickerStatus" role="status" aria-live="polite"></p>
      <div class="sticker-preview" id="stickerPreview"></div>
      <div class="share-foot">
        <button class="btn" id="stickerClose" type="button">${escapeHtml(t('common.close'))}</button>
        <span class="sticker-changed hidden" id="stickerChangedCount"></span>
        <button class="btn hidden" id="stickerSaveChanged" type="button" title="${escapeAttr(t('stickers.saveChangedTitle'))}">${escapeHtml(t('stickers.saveChanged'))}</button>
        <button class="btn btn-primary" id="stickerSave" type="button" disabled>${escapeHtml(t('stickers.save'))}</button>
      </div>
    </div>
  </div>`;
}

// What the open dialog works on. run tells a late answer from an earlier
// opening apart from the current one.
let run = 0;
let model = null;
let returnFocus = null;
// Set once this webview refused a page with a logo that is not a PNG (see
// save): from then on such logos print as their letter, and the check of
// what changed counts them so.
let pngOnly = false;

// paintable tells which logos the sheet of m paints: those that decoded,
// only the PNGs once pngOnly is set.
const paintable = (m) => (src) => m.images.has(src) && (!pngOnly || /^data:image\/png/i.test(src));

const say = (text, kind = '') => {
  const el = $('stickerStatus');
  if (!el) return;
  el.textContent = text || '';
  el.className = `sticker-status${kind ? ` is-${kind}` : ''}`;
};

// speakersHTML is one small card per speaker: a tick that puts it on the
// sheet, its name with the model beside it, and the white/dark choice. The
// cards sit in a grid that scrolls on its own, so a network of many speakers
// does not push the preview out of the dialog.
function speakersHTML(speakers) {
  return speakers.map((sp, i) => {
    const on = sp.chosen !== false;
    return `<div class="sticker-speaker${on ? '' : ' is-left-out'}" role="group" aria-labelledby="stickerSp-${i}">
      <label class="sticker-speaker-name"><input type="checkbox" class="sticker-pick" data-speaker="${i}" title="${escapeAttr(t('stickers.pickTitle'))}"${on ? ' checked' : ''}> <strong id="stickerSp-${i}" title="${escapeAttr(sp.name)}">${escapeHtml(sp.name)}</strong> <span class="muted small" title="${escapeAttr(sp.model)}">${escapeHtml(sp.model)}</span></label>
      <span class="sticker-housing" role="radiogroup" aria-label="${escapeAttr(t('stickers.housing'))}">
        ${['white', 'dark'].map((h) => `<label><input type="radio" name="stickerHousing-${i}" value="${h}" data-speaker="${i}"${sp.housing === h ? ' checked' : ''}${on ? '' : ' disabled'}> ${escapeHtml(t(h === 'white' ? 'stickers.white' : 'stickers.dark'))}</label>`).join('')}
      </span>
    </div>`;
  }).join('');
}

// syncChoice brings the save button and the hint in line with how many
// speakers are ticked: with none there is no sheet to save.
function syncChoice() {
  const m = model;
  const btn = $('stickerSave');
  if (!m || !btn) return;
  const none = !chosenSpeakers(m.speakers).length;
  if (!m.saving) btn.disabled = none;
  const el = $('stickerStatus');
  const hint = t('stickers.noneChosen');
  if (none) say(hint);
  else if (el && el.textContent === hint) say('');
}

// syncChanged shows the button that saves a sheet of only what changed since
// the last saved one, with the number of changed keys beside it, when there
// is such a sheet (changedPlan, worked out after every redraw).
function syncChanged() {
  const m = model;
  const btn = $('stickerSaveChanged');
  const count = $('stickerChangedCount');
  if (!btn || !count) return;
  const plan = m && m.changed;
  const show = !!(plan && plan.offered);
  btn.classList.toggle('hidden', !show);
  count.classList.toggle('hidden', !show);
  count.textContent = show ? t('stickers.changedCount', { n: plan.count }) : '';
  btn.disabled = !show || !!(m && m.saving);
}

// skippedHTML names the speakers that did not answer, under the grid.
function skippedHTML(skipped) {
  return skipped.map((name) => `<p class="sticker-skipped">${escapeHtml(t('stickers.skipped', { name }))}</p>`).join('');
}

// homeScreenTexts are the steps of the Settings card that puts the phone
// remote on a home screen, for the end of the sheet. Their markup is dropped
// by the layout.
function homeScreenTexts() {
  return {
    title: t('settingsView.phoneHowtoSummary'),
    iosTitle: `${t('settingsView.phoneIosTitle')} (${t('settingsView.phoneIosChip')})`,
    ios: [t('settingsView.phoneIos1'), t('settingsView.phoneIos2'), t('settingsView.phoneIos3'), t('settingsView.phoneIos4')],
    iosNote: t('settingsView.phoneIosNote'),
    androidTitle: `${t('settingsView.phoneAndroidTitle')} (${t('settingsView.phoneAndroidChip')})`,
    android: [t('settingsView.phoneAndroid1'), t('settingsView.phoneAndroid2'), t('settingsView.phoneAndroid3'), t('settingsView.phoneAndroid4')],
    androidNote: t('settingsView.phoneAndroidNote'),
  };
}

// sheetTexts are the translated words on a sheet. A sheet of only what
// changed leaves out the home screen steps: they are on the sheet before.
function sheetTexts(withGuide) {
  return { instruction: t('stickers.sheetInstruction'), control: t('stickers.sheetControl'), remote: t('stickers.remoteHeader'), homeScreen: withGuide ? homeScreenTexts() : null };
}

// redraw lays the sheet out again and paints the preview. Called after the
// speakers were read, after every colour switch, when a speaker is ticked or
// unticked and when Large text changes. Only the ticked speakers go on the
// sheet, with their remote stickers.
async function redraw(mine) {
  const m = model;
  if (!m) return;
  // Until the logos are loaded again, what changed is not known.
  m.changed = null;
  syncChanged();
  m.sheet = chosenSpeakers(m.speakers);
  // Keys pressed twice print under the key's name on the same sticker; the
  // note says so while a speaker on the sheet has any (#2560).
  const twiceNote = $('stickerTwiceNote');
  if (twiceNote) twiceNote.classList.toggle('hidden', !sheetHasTwice(m.sheet));
  m.layout = layoutStickers(m.sheet, {
    measure: m.measure,
    squeeze: m.squeeze,
    large: m.large,
    texts: sheetTexts(true),
  });
  m.images = await loadImages(m.layout);
  if (mine !== run || model !== m) return;
  // What changed is compared with the logos as they are painted now; a logo
  // that could not be loaded is not compared (checkSheet). The out-of-date
  // marker takes the same answer.
  m.changed = checkSheet(m.speakers, paintable(m));
  syncChanged();
  syncStickerEntry();
  const preview = $('stickerPreview');
  if (!preview) return;
  preview.innerHTML = '';
  m.layout.pages.forEach((page, i) => {
    const canvas = document.createElement('canvas');
    canvas.className = 'sticker-page';
    canvas.setAttribute('role', 'img');
    canvas.setAttribute('aria-label', t('stickers.pageN', { n: i + 1, total: m.layout.pages.length }));
    drawPage(canvas, page, { dpi: PREVIEW_DPI, images: m.images });
    preview.appendChild(canvas);
  });
}

// pagePNGs paints every page at print resolution and reads it back.
function pagePNGs(m, images) {
  const canvas = document.createElement('canvas');
  return m.layout.pages.map((page) => drawPage(canvas, page, { dpi: PRINT_DPI, images }).toDataURL('image/png'));
}

// save saves the sheet as a PDF: the whole sheet, or with changedOnly the
// sheet of only what changed since the last saved one (changedPlan).
async function save(mine, changedOnly = false) {
  const m = model;
  const btn = $('stickerSave');
  const btnChanged = $('stickerSaveChanged');
  if (!m || !m.layout || !m.layout.pages.length || !btn || m.saving) return;
  if (changedOnly && !(m.changed && m.changed.offered)) return;
  m.saving = true;
  btn.disabled = true;
  if (btnChanged) btnChanged.disabled = true;
  say(t('stickers.saving'));
  try {
    // What is on this sheet, even if the ticks change while it is saved.
    let sheet = m.sheet;
    let drawn = { layout: m.layout };
    let images = m.images;
    if (changedOnly) {
      sheet = m.changed.sheet;
      drawn = { layout: layoutStickers(sheet, { measure: m.measure, squeeze: m.squeeze, large: m.large, texts: sheetTexts(false) }) };
      images = await loadImages(drawn.layout);
      if (mine !== run) return;
    }
    // Let the line appear before the pages are painted, which blocks for a moment.
    await new Promise((r) => setTimeout(r, 30));
    let pages;
    let used = images;
    try {
      pages = pagePNGs(drawn, used);
    } catch {
      // A webview that treats a logo as foreign content refuses to hand the
      // page back. The codes are plain PNGs it never objects to, so the sheet
      // is painted again with letter tiles instead of failing.
      used = new Map([...images].filter(([src]) => /^data:image\/png/i.test(src)));
      pages = pagePNGs(drawn, used);
      pngOnly = true;
    }
    const path = await SaveStickerPDF(pages);
    if (mine !== run) return;
    if (!path) { say(''); return; } // cancelled in the save dialog
    // A speaker left off the sheet keeps its old sticker, and with it its
    // out-of-date marker. What is remembered is what was painted: a logo
    // that fell back to its letter tile is remembered as the letter.
    const rec = printedRecord(sheet, (src) => used.has(src));
    rememberPrinted(rec.fingerprints, undefined, rec.looks);
    clearStale(sheet.map((sp) => sp.id));
    m.changed = checkSheet(m.speakers, paintable(m));
    syncStickerEntry();
    say(t('stickers.saved', { path }), 'ok');
  } catch (e) {
    if (mine === run) say(t('stickers.failed', { err: friendlyErrorText(e) }), 'error');
  } finally {
    m.saving = false;
    if (mine === run) { syncChoice(); syncChanged(); }
  }
}

// openStickerDialog reads every speaker and shows the sheet. Opening it is
// "first use": the one-time hint is not shown again.
export async function openStickerDialog() {
  const modal = $('stickerModal');
  if (!modal) return;
  finishHint();
  syncStickerEntry();
  const mine = ++run;
  model = null;
  returnFocus = document.activeElement;
  $('stickerSpeakers').innerHTML = '';
  $('stickerSkipped').innerHTML = '';
  $('stickerPreview').innerHTML = '';
  const saveBtn = $('stickerSave');
  saveBtn.disabled = true;
  const largeBox = $('stickerLarge');
  largeBox.checked = largeTextOn();
  largeBox.onchange = () => {
    setLargeText(largeBox.checked);
    if (!model) return;
    model.large = largeBox.checked;
    redraw(run);
  };
  saveBtn.onclick = () => { save(run); };
  const changedBtn = $('stickerSaveChanged');
  changedBtn.classList.add('hidden');
  $('stickerChangedCount').classList.add('hidden');
  changedBtn.onclick = () => { save(run, true); };
  $('stickerClose').onclick = closeStickerDialog;
  modal.onclick = (e) => { if (e.target === modal) closeStickerDialog(); };
  modal.onkeydown = (e) => {
    if (e.key === 'Escape') { e.preventDefault(); closeStickerDialog(); return; }
    if (e.key !== 'Tab') return;
    const focusables = [...modal.querySelectorAll('button, input, [href]')]
      .filter((el) => !el.disabled && el.offsetParent !== null);
    if (!focusables.length) return;
    const first = focusables[0];
    const last = focusables[focusables.length - 1];
    if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
  };
  modal.classList.remove('hidden');
  $('stickerClose').focus();
  say(t('stickers.loading'));

  const { speakers, skipped } = await collectSpeakers(state.boxes, { GetPresets, PhoneAddressFor, PhoneQR, ResolveStationLogo, StickerImage });
  if (mine !== run || modal.classList.contains('hidden')) return;
  model = { speakers, skipped, measure: makeMeasure(), squeeze: squeezeFor(), large: largeBox.checked, layout: null, images: new Map(), sheet: [], changed: null, saving: false };
  const list = $('stickerSpeakers');
  list.innerHTML = speakersHTML(speakers);
  $('stickerSkipped').innerHTML = skippedHTML(skipped);
  list.onchange = (e) => {
    const input = e.target;
    if (!input) return;
    const sp = speakers[Number(input.dataset.speaker)];
    if (!sp) return;
    if (input.type === 'checkbox') {
      // Ticked or not: the speaker goes on the sheet or comes off it, its
      // own sticker and its remote sticker together.
      sp.chosen = input.checked;
      setStickerChosen(sp.id, sp.chosen);
      const card = input.closest('.sticker-speaker');
      if (card) {
        card.classList.toggle('is-left-out', !sp.chosen);
        card.querySelectorAll('input[type="radio"]').forEach((r) => { r.disabled = !sp.chosen; });
      }
      syncChoice();
      redraw(run);
      return;
    }
    if (input.type !== 'radio' || !input.checked) return;
    sp.housing = input.value === 'white' ? 'white' : 'dark';
    setHousing(sp.id, sp.housing);
    redraw(run);
  };
  if (!speakers.length) { say(t('stickers.none'), 'error'); return; }
  await redraw(mine);
  if (mine !== run) return;
  say('');
  syncChoice();
}

export function closeStickerDialog() {
  const modal = $('stickerModal');
  if (!modal || modal.classList.contains('hidden')) return;
  modal.classList.add('hidden');
  run++;
  model = null;
  // The preview canvases are large; drop them with the dialog.
  $('stickerPreview').innerHTML = '';
  if (returnFocus && typeof returnFocus.focus === 'function') {
    try { returnFocus.focus(); } catch { /* element gone */ }
  }
  returnFocus = null;
}

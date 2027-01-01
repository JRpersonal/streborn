// views/settings/backupmodel.js: the restore dialog of the backup card, as
// plain data and HTML strings so it is tested without a DOM.
//
// OpenBackup (Go) answers a preview: the backed-up speakers, each with the
// speaker it matches today by device ID (or none), and every speaker known
// now. The dialog starts with each backed-up speaker going back onto its own
// speaker, lets the user point one at another speaker (a replacement, or a
// speaker that came back as a new device after a factory reset), and sends
// the choice to RestoreBackup, whose per-speaker result is drawn at the end.

import { escapeHtml, escapeAttr } from '../../utils.js';
import { t, getLocale } from '../../i18n/index.js';
import { parsePresetConflict, presetConflictNote } from '../../presetmove.js';
import { isPortableSpeaker } from '../../speakercheck.js';

// The settings a backup can carry, in the order Go restores them
// (backup_settings.go). Each has a backup.setting.<key> label.
export const SETTING_KEYS = [
  'name', 'region', 'language', 'bass', 'speakerLevels', 'maxVolume', 'startVolume',
  'standbyClock', 'resumeOnPowerOn', 'folderKeysFromTop', 'displayTrack', 'displayClock', 'displayMessages',
  'displaySplash', 'displayNotices', 'batteryWarnTone', 'spotifyQuality', 'usServices',
  'titleSwap', 'mediaServers', 'webhooks', 'groupKeys', 'keyActions', 'alarms',
  'permanentGroup', 'airplayOpt',
];

// The reasons Go gives for a skipped setting (backup.reason.<code>).
export const REASON_CODES = ['unsupported', 'outOfRange', 'missingSpeakers', 'otherGroup', 'newerSchema'];

const sameId = (a, b) => !!a && !!b && String(a).toUpperCase() === String(b).toUpperCase();

export function boxFor(preview, host) {
  return ((preview && preview.boxes) || []).find((b) => b.host === host) || null;
}

// settingsCount counts what the settings checkbox restores; the name has its
// own checkbox.
export function settingsCount(sp) {
  return ((sp && sp.settings) || []).filter((k) => k !== 'name').length;
}

export function hasName(sp) {
  return ((sp && sp.settings) || []).includes('name');
}

// isTransfer: the backed-up speaker goes onto a speaker that is not itself.
export function isTransfer(sp, box) {
  return !!box && !sameId(sp && sp.deviceId, box.deviceId);
}

export function modelDiffers(sp, box) {
  if (!sp || !box || !sp.model || !box.model) return false;
  return String(sp.model).toLowerCase() !== String(box.model).toLowerCase();
}

// rowFor sets a row's choices for a target: everything on, the name only when
// the speaker gets its own settings back, nothing without a target. Moving the name onto another
// speaker is a deliberate choice, so it starts off there. The target's id goes
// along: its address may be another speaker's by the time Restore is pressed.
export function rowFor(sp, host, preview) {
  const box = host ? boxFor(preview, host) : null;
  return {
    index: sp.index,
    host: box ? box.host : '',
    deviceId: (box && box.deviceId) || '',
    presets: !!box && (sp.presets || 0) > 0,
    settings: !!box && settingsCount(sp) > 0 && !sp.newer,
    name: !!box && hasName(sp) && !sp.newer && !isTransfer(sp, box),
  };
}

// defaultRows: every backed-up speaker onto the speaker it matched.
export function defaultRows(preview) {
  return ((preview && preview.speakers) || []).map((sp) => rowFor(sp, sp.match ? sp.match.host : '', preview));
}

// duplicateHosts: targets two rows share. Go refuses that (the second would
// undo the first), so the dialog says it before.
export function duplicateHosts(rows) {
  const seen = new Set();
  const dup = new Set();
  for (const r of rows || []) {
    if (!r.host) continue;
    if (seen.has(r.host)) dup.add(r.host);
    seen.add(r.host);
  }
  return dup;
}

export function rowDoesSomething(r) {
  return !!(r && r.host && (r.presets || r.settings || r.name));
}

// restorePayload is the JSON RestoreBackup takes.
export function restorePayload(rows) {
  return JSON.stringify((rows || []).filter(rowDoesSomething).map((r) => ({
    index: r.index, host: r.host, deviceId: r.deviceId || '', presets: !!r.presets, settings: !!r.settings, name: !!r.name,
  })));
}

export function canRestore(rows, favChecked, favCount) {
  if (duplicateHosts(rows).size) return false;
  return (rows || []).some(rowDoesSomething) || (!!favChecked && favCount > 0);
}

function boxOptionLabel(b) {
  const parts = [b.name || b.host];
  if (b.model) parts.push(`(${b.model})`);
  if (b.offline) parts.push(t('backup.offline'));
  return parts.join(' ');
}

function dateLabel(iso) {
  const d = iso ? new Date(iso) : null;
  if (!d || Number.isNaN(d.getTime())) return '';
  try { return d.toLocaleDateString(getLocale()); } catch { return d.toLocaleDateString(); }
}

// planHTML draws the dialog: one block per backed-up speaker with its target
// picker and checkboxes, the favorites line, and the Restore button.
export function planHTML(preview, rows, favChecked = true) {
  const speakers = (preview && preview.speakers) || [];
  const boxes = (preview && preview.boxes) || [];
  const dup = duplicateHosts(rows);
  const favCount = (preview && preview.favCount) || 0;
  const date = dateLabel(preview && preview.createdAt);
  const blocks = speakers.map((sp, i) => {
    const r = rows[i] || rowFor(sp, '', preview);
    const box = r.host ? boxFor(preview, r.host) : null;
    const opts = [`<option value=""${r.host ? '' : ' selected'}>${escapeHtml(t('backup.skipTarget'))}</option>`]
      .concat(boxes.map((b) => `<option value="${escapeAttr(b.host)}"${b.host === r.host ? ' selected' : ''}>${escapeHtml(boxOptionLabel(b))}</option>`))
      .join('');
    const off = !r.host ? ' disabled' : '';
    const nSet = settingsCount(sp);
    const notes = [];
    if (sp.newer) notes.push(`<div class="setup-warn">${escapeHtml(t('backup.newerSettings'))}</div>`);
    else if (!sp.settings || !sp.settings.length) notes.push(`<div class="muted small">${escapeHtml(t('backup.noSettings'))}</div>`);
    if (box && modelDiffers(sp, box)) {
      notes.push(`<div class="setup-warn" data-bk-model-warn="${i}">${escapeHtml(t('backup.modelDiffers', { from: sp.model, to: box.model }))}</div>`);
    }
    if (box && isTransfer(sp, box)) {
      notes.push(`<div class="muted small" data-bk-transfer="${i}">${escapeHtml(t('backup.transferNote', { from: sp.name, to: box.name || box.host }))}</div>`);
    }
    if (r.host && dup.has(r.host)) notes.push(`<div class="setup-err">${escapeHtml(t('backup.duplicate'))}</div>`);
    const nameLabel = hasName(sp) ? t('backup.nameToo') : '';
    return `<div class="backup-row" data-bk-row="${i}" style="padding:8px 0;border-top:1px solid var(--c-border)">
      <div style="display:flex;flex-wrap:wrap;gap:8px;align-items:center">
        <strong>${escapeHtml(sp.name || '?')}</strong>${sp.model ? `<span class="muted small">${escapeHtml(sp.model)}</span>` : ''}
        <span class="muted small" aria-hidden="true">→</span>
        <label class="small"><span class="visually-hidden">${escapeHtml(t('backup.colTarget'))}</span>
          <select data-bk-target="${i}" aria-label="${escapeAttr(t('backup.targetFor', { name: sp.name || '?' }))}">${opts}</select></label>
      </div>
      <div style="display:flex;flex-wrap:wrap;gap:12px;margin-top:6px">
        <label class="small"><input type="checkbox" data-bk-presets="${i}"${r.presets ? ' checked' : ''}${off || !sp.presets ? ' disabled' : ''} /> ${escapeHtml(t('backup.presets', { n: sp.presets || 0 }))}</label>
        <label class="small"><input type="checkbox" data-bk-settings="${i}"${r.settings ? ' checked' : ''}${off || !nSet || sp.newer ? ' disabled' : ''} /> ${escapeHtml(t('backup.settings', { n: nSet }))}</label>
        ${nameLabel ? `<label class="small"><input type="checkbox" data-bk-name="${i}"${r.name ? ' checked' : ''}${off || sp.newer ? ' disabled' : ''} /> ${escapeHtml(nameLabel)}</label>` : ''}
      </div>
      ${notes.join('')}
    </div>`;
  }).join('');
  const fav = favCount > 0
    ? `<label class="small" style="display:block;margin:8px 0"><input type="checkbox" id="backupFavChk"${favChecked ? ' checked' : ''} /> ${escapeHtml(t('backup.favorites', { n: favCount }))}</label>`
    : '';
  return `<div class="backup-plan" id="backupPlan">
    <div class="muted small">${escapeHtml(date ? t('backup.fileFrom', { date }) : '')}</div>
    <p class="muted small" style="margin:6px 0">${escapeHtml(t('backup.restoreIntro'))}</p>
    ${blocks}
    ${fav}
    <div class="setting-row" style="margin-top:8px">
      <button class="btn btn-mini btn-primary" id="backupRestoreGo"${canRestore(rows, favChecked, favCount) ? '' : ' disabled'}>${escapeHtml(t('backup.restoreBtn'))}</button>
      <button class="btn btn-mini" id="backupRestoreCancel">${escapeHtml(t('common.cancel'))}</button>
    </div>
  </div>`;
}

function settingLabel(key) {
  return SETTING_KEYS.includes(key) ? t(`backup.setting.${key}`) : key;
}

function skippedLabel(o) {
  const reason = REASON_CODES.includes(o.reason) ? t(`backup.reason.${o.reason}`, { detail: o.detail || '' }) : (o.detail || '');
  return reason ? `${settingLabel(o.key)} (${reason})` : settingLabel(o.key);
}

// noAnswerText: how to restart a speaker that does not say who it is. A
// Portable runs on its battery, so unplugging it does nothing (powercycle.js).
function noAnswerText(r) {
  return isPortableSpeaker({ model: r.targetModel }) ? t('backup.resultNoAnswerPortable') : t('backup.resultNoAnswer');
}

// restoreResultHTML draws RestoreBackup's per-speaker outcome: what was written,
// what already matched, what was skipped and why, what failed.
export function restoreResultHTML(results, favAdded = 0) {
  const parts = (results || []).map((r) => {
    const head = r.transfer
      ? t('backup.resultTransfer', { from: r.source, to: r.target })
      : r.target;
    const lines = [];
    if (r.error === 'offline') lines.push(`<div class="setup-warn">${escapeHtml(t('backup.resultOffline'))}</div>`);
    else if (r.error === 'no answer') lines.push(`<div class="setup-warn">${escapeHtml(noAnswerText(r))}</div>`);
    else if (r.error) lines.push(`<div class="setup-err">${escapeHtml(t('backup.resultNotFound'))}</div>`);
    if (r.presetsWritten) lines.push(`<div class="setup-ok">${escapeHtml(t('backup.resultPresets', { n: r.presetsWritten }))}</div>`);
    if (r.presetsSkipped) lines.push(`<div class="setup-warn">${escapeHtml(t('backup.resultPresetsSkipped', { n: r.presetsSkipped }))}</div>`);
    if (r.presetsError) {
      // A station the speaker already has on another key: in words, with the key's name.
      const conflict = parsePresetConflict(r.presetsError);
      lines.push(`<div class="setup-err">${escapeHtml(t('backup.resultPresetsError', { error: conflict ? presetConflictNote(conflict, t) : r.presetsError }))}</div>`);
    }
    const by = (status) => (r.settings || []).filter((o) => o.status === status);
    const applied = by('applied');
    const unchanged = by('unchanged');
    const skipped = by('skipped');
    const failed = by('failed');
    if (applied.length) lines.push(`<div class="setup-ok">${escapeHtml(t('backup.resultApplied', { list: applied.map((o) => settingLabel(o.key)).join(', ') }))}</div>`);
    if (unchanged.length) lines.push(`<div class="muted small">${escapeHtml(t('backup.resultUnchanged', { list: unchanged.map((o) => settingLabel(o.key)).join(', ') }))}</div>`);
    if (skipped.length) lines.push(`<div class="setup-warn" data-bk-skipped>${escapeHtml(t('backup.resultSkipped', { list: skipped.map(skippedLabel).join('; ') }))}</div>`);
    if (failed.length) lines.push(`<div class="setup-err">${escapeHtml(t('backup.resultFailed', { list: failed.map((o) => `${settingLabel(o.key)} (${o.detail || ''})`).join('; ') }))}</div>`);
    const air = applied.find((o) => o.key === 'airplayOpt');
    if (air) lines.push(`<div class="setup-warn">${escapeHtml(t(air.detail === 'unplug' ? 'backup.airplayUnplug' : 'backup.airplayRestart', { name: r.target }))}</div>`);
    return `<div class="backup-result" style="padding:6px 0;border-top:1px solid var(--c-border)"><strong>${escapeHtml(head)}</strong>${lines.join('')}</div>`;
  });
  if (favAdded) parts.push(`<div class="setup-ok">${escapeHtml(t('backup.resultFavs', { n: favAdded }))}</div>`);
  if (!parts.length) parts.push(`<div class="muted small">${escapeHtml(t('backup.nothingChosen'))}</div>`);
  return `<div class="backup-results" id="backupResults"><h4 style="margin:6px 0">${escapeHtml(t('backup.resultTitle'))}</h4>${parts.join('')}</div>`;
}

// exportDoneHTML is what the card says after a backup was saved: the counts,
// the speakers left out, and, when a speaker's webhooks went into the file,
// that the file holds their addresses and is best kept private.
export function exportDoneHTML(r) {
  const res = r || {};
  const skipped = res.skipped || [];
  let html = `<div class="setup-ok">${escapeHtml(t('settingsView.backupExportDone', {
    favs: res.favorites || 0, speakers: res.speakers || 0, presets: res.presets || 0, settings: res.settings || 0,
  }))}</div>`;
  if (skipped.length) html += `<div class="setup-warn">${escapeHtml(t('settingsView.backupNotReached', { names: skipped.join(', ') }))}</div>`;
  if (knewNoSpeaker(res)) html += `<div class="setup-warn">${escapeHtml(t('settingsView.backupNoSpeakers'))}</div>`;
  if ((res.webhooks || 0) > 0) html += `<div class="setup-warn" data-bk-private>${escapeHtml(t('settingsView.backupPrivateNote'))}</div>`;
  return html;
}

// knewNoSpeaker: the backup holds the favorites only, and there is no speaker
// to name as left out, because the search had found none.
function knewNoSpeaker(res) {
  return !res.speakers && !(res.skipped && res.skipped.length);
}

// exportDoneTone: a plain success fades, a line to be read does not.
export function exportDoneTone(r) {
  const res = r || {};
  return knewNoSpeaker(res) || (res.skipped && res.skipped.length) || (res.webhooks || 0) > 0 ? 'warn' : 'ok';
}

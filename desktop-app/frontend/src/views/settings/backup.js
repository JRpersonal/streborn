// views/settings/backup.js: the backup card (#778) of Speaker settings.
// Saves the favorites, every speaker's preset keys and every speaker's
// settings into one file, and restores them: each speaker back onto itself,
// or one speaker's settings onto another speaker the user picks.
//
// The heavy lifting is Go-side (app_backup.go, backup_settings.go: the
// dialogs, the reads and the writes); this wiring contributes the favorites,
// which live in the frontend's localStorage, and draws the restore dialog and
// its result (backupmodel.js).

import { $, escapeHtml, escapeAttr } from '../../utils.js';
import { t } from '../../i18n/index.js';
import { ExportBackup, OpenBackup, RestoreBackup } from '../../api.js';
import { deps, helpBlock } from './shared.js';
import { fadeOk } from '../../shell2/feedback.js';
import { defaultRows, rowFor, planHTML, resultHTML, restorePayload, canRestore } from './backupmodel.js';

export function renderBackupSection() {
  return `
    <div data-ui2-sec="backup" class="settings-section" id="backupSection">
      <h3>${escapeHtml(t('settingsView.backupHeading'))}<span class="str-badge" title="${escapeAttr(t('common.strOnlyHint'))}">${escapeHtml(t('common.strOnly'))}</span></h3>
      ${helpBlock(t('settingsView.backupHelp'), 'p', 'muted small')}
      <div class="setting-row">
        <button class="btn btn-mini" id="backupExportBtn">${escapeHtml(t('settingsView.backupExportBtn'))}</button>
        <button class="btn btn-mini" id="backupImportBtn">${escapeHtml(t('settingsView.backupImportBtn'))}</button>
      </div>
      <div id="backupResult" class="muted small" style="margin-top:8px"></div>
    </div>`;
}

function errorHTML(e) {
  return `<div class="setup-err">${escapeHtml(String((e && e.message) || e))}</div>`;
}

export function wireBackupSection() {
  const bkExport = $('backupExportBtn');
  if (bkExport) {
    bkExport.onclick = async () => {
      const out = $('backupResult');
      bkExport.disabled = true;
      if (out) out.innerHTML = `<div class="muted small">${escapeHtml(t('common.loading'))}</div>`;
      try {
        const favs = deps.favStationsJSON ? deps.favStationsJSON() : '[]';
        const r = await ExportBackup(favs);
        if (out) {
          if (r && r.canceled) { out.innerHTML = ''; }
          else {
            const skipped = (r && r.skipped) || [];
            out.innerHTML = `<div class="setup-ok">${escapeHtml(t('settingsView.backupExportDone', {
              favs: (r && r.favorites) || 0, speakers: (r && r.speakers) || 0, presets: (r && r.presets) || 0,
              settings: (r && r.settings) || 0,
            }))}</div>` + (skipped.length
              ? `<div class="setup-warn">${escapeHtml(t('settingsView.backupNotReached', { names: skipped.join(', ') }))}</div>` : '');
            // A plain success leaves on its own (feedback.js); a line naming
            // speakers that were left out stays to be read.
            const shown = String(Date.now());
            out.dataset.bkShown = shown;
            fadeOk(skipped.length ? 'warn' : 'ok', () => out.dataset.bkShown === shown, () => { out.innerHTML = ''; });
          }
        }
      } catch (e) {
        if (out) out.innerHTML = errorHTML(e);
      }
      bkExport.disabled = false;
    };
  }
  const bkImport = $('backupImportBtn');
  if (bkImport) {
    bkImport.onclick = async () => {
      const out = $('backupResult');
      if (out) out.dataset.bkShown = '';
      bkImport.disabled = true;
      if (out) out.innerHTML = `<div class="muted small">${escapeHtml(t('common.loading'))}</div>`;
      try {
        const preview = await OpenBackup();
        if (!preview || preview.canceled) { if (out) out.innerHTML = ''; }
        else if (out) showPlan(out, preview, bkImport);
      } catch (e) {
        if (out) out.innerHTML = errorHTML(e);
      }
      bkImport.disabled = false;
    };
  }
}

// showPlan draws the restore dialog into out and keeps it in step with the
// user's choices until Restore or Cancel.
function showPlan(out, preview, importBtn) {
  const rows = defaultRows(preview);
  let favChecked = true;
  const paint = () => {
    out.innerHTML = planHTML(preview, rows, favChecked);
    wire();
  };
  const wire = () => {
    out.querySelectorAll('[data-bk-target]').forEach((sel) => {
      sel.onchange = () => {
        const i = Number(sel.dataset.bkTarget);
        rows[i] = rowFor(preview.speakers[i], sel.value, preview);
        paint();
      };
    });
    for (const field of ['presets', 'settings', 'name']) {
      out.querySelectorAll(`[data-bk-${field}]`).forEach((chk) => {
        chk.onchange = () => {
          rows[Number(chk.getAttribute(`data-bk-${field}`))][field] = chk.checked;
          const go = $('backupRestoreGo');
          if (go) go.disabled = !canRestore(rows, favChecked, preview.favCount || 0);
        };
      });
    }
    const fav = $('backupFavChk');
    if (fav) {
      fav.onchange = () => {
        favChecked = fav.checked;
        const go = $('backupRestoreGo');
        if (go) go.disabled = !canRestore(rows, favChecked, preview.favCount || 0);
      };
    }
    const cancel = $('backupRestoreCancel');
    if (cancel) cancel.onclick = () => { out.innerHTML = ''; };
    const go = $('backupRestoreGo');
    if (go) {
      go.onclick = async () => {
        go.disabled = true;
        if (importBtn) importBtn.disabled = true;
        out.innerHTML = `<div class="muted small">${escapeHtml(t('backup.restoring'))}</div>`;
        try {
          const payload = restorePayload(rows);
          const r = payload === '[]' ? { results: [] } : await RestoreBackup(payload);
          let favAdded = 0;
          if (favChecked && deps.mergeFavStations && typeof preview.favorites === 'string' && preview.favorites) {
            favAdded = (deps.mergeFavStations(preview.favorites) || {}).added || 0;
          }
          out.innerHTML = resultHTML((r && r.results) || [], favAdded);
          deps.loadPresets && deps.loadPresets();
        } catch (e) {
          out.innerHTML = errorHTML(e);
        }
        if (importBtn) importBtn.disabled = false;
      };
    }
  };
  paint();
}

// views/settings/actions.js: the Actions group of Speaker settings. Find the
// speaker, save the logs, email support, reboot, the rival-tool cleanup, the
// true factory reset, removing STR, and backup and restore of favorites and
// presets. Repairing the hardware keys lives in the expert area (advanced.js).

import { state } from '../../state.js';
import { $, escapeHtml, escapeAttr, showToast, encodeURIStrict } from '../../utils.js';
import { t } from '../../i18n/index.js';
import { purgeSpeakerLocalState } from '../../speakerPurge.js';
import { identifyOutcome } from '../../boxstate.js';
import { runConflictCleanup } from '../../conflictcleanup.js';
import { checkTargets, needsAttention, precheckHTML, runSpeakerChecks, supportMailBody } from '../../speakercheck.js';
import {
  RebootBox,
  ExportBackup,
  ImportBackup,
  SaveDiagnosticBundle,
  BrowserOpenURL,
  TrueFactoryReset,
  UninstallSTR,
  RemoveConflictingMod,
  IdentifyBox,
  CheckSpeaker,
  SpeakerRestartPlan,
  RestartSpeaker,
  isMissingBinding,
} from '../../api.js';
import { restartPlanFor, restartConfirmBody, restartSpeaker, restartDoneText, restartAgentOnly, RESTART_HINT_MS } from '../../restartspeaker.js';
import { deps, helpBlock, renderSTRRemovedPanel, confirmFor, reportError, reportDone, settingsBoxLabel, openSpeakerListAt } from './shared.js';
import { resetLeftTheList } from '../../speakerremove.js';
import { busyRefusalText } from '../../update/shared.js';

export function renderActionSections(ctx) {
  const { box } = ctx;
  return {
    group: 'actions',
    html: `
    <div data-ui2-sec="actions" class="settings-section">
      <h3>${escapeHtml(t('settingsView.actionsHeading'))}</h3>
      <div class="actions-grid">
        <button class="btn btn-mini" id="boxIdentifyBtn">${escapeHtml(t('settingsView.identifyBtn'))}</button>
        <p class="muted small">${escapeHtml(t('settingsView.identifyHelp'))}</p>
        <button class="btn btn-mini" id="boxSaveLogsBtn">${escapeHtml(t('footer.saveLogs'))}</button>
        <p class="muted small">${escapeHtml(t('settingsView.saveLogsHelp'))}</p>
        <button class="btn btn-mini" id="boxEmailSupportBtn">${escapeHtml(t('settingsView.emailSupport'))}</button>
        <p class="muted small">${escapeHtml(t('settingsView.emailSupportHelp'))}</p>
        <button class="btn btn-mini btn-warning" id="boxRebootBtn">${escapeHtml(t('speaker.reboot'))}</button>
        <p class="muted small">${escapeHtml(t('settingsView.rebootHelp'))}</p>
        ${box && box.conflictingMod ? `<button class="btn btn-mini btn-warning" id="boxRemoveConflictBtn">${escapeHtml(t('settingsView.removeConflictBtn', { mod: box.conflictingMod }))}</button>
        <p class="muted small">${escapeHtml(t('settingsView.removeConflictHelp', { mod: box.conflictingMod }))}</p>` : ''}
        ${box && !box.conflictingMod && box.foreignCloudURL ? `<button class="btn btn-mini btn-warning" id="boxRemoveConflictBtn">${escapeHtml(t('settingsView.healCloudURLBtn'))}</button>
        <p class="muted small">${escapeHtml(t('settingsView.healCloudURLHelp', { url: box.foreignCloudURL }))}</p>` : ''}
        <hr class="actions-divider" />
        <button class="btn btn-mini btn-danger" id="boxTrueFactoryResetBtn">${escapeHtml(t('settingsView.trueFactoryResetBtn'))}</button>
        <p class="muted small">${escapeHtml(t('settingsView.trueFactoryResetHelpShort'))}</p>
        <button class="btn btn-mini btn-danger" id="boxRemoveSTRBtn">${escapeHtml(t('settingsView.removeSTRBtn'))}</button>
        <p class="muted small">${escapeHtml(t('settingsView.removeSTRHelp'))}</p>
      </div>
    </div>

    <div data-ui2-sec="backup" class="settings-section" id="backupSection">
      <h3>${escapeHtml(t('settingsView.backupHeading'))}<span class="str-badge" title="${escapeAttr(t('common.strOnlyHint'))}">${escapeHtml(t('common.strOnly'))}</span></h3>
      ${helpBlock(t('settingsView.backupHelp'), 'p', 'muted small')}
      <div class="setting-row">
        <button class="btn btn-mini" id="backupExportBtn">${escapeHtml(t('settingsView.backupExportBtn'))}</button>
        <button class="btn btn-mini" id="backupImportBtn">${escapeHtml(t('settingsView.backupImportBtn'))}</button>
      </div>
      <div id="backupResult" class="muted small" style="margin-top:8px"></div>
    </div>
  `,
  };
}

export function wireActionSections(ctx) {
  const { box } = ctx;

  // Backup and restore (#778): favorites + every speaker's presets into one
  // JSON file, and back. The heavy lifting is Go-side (ExportBackup /
  // ImportBackup own the dialogs, the preset reads and the restore writes);
  // this wiring only contributes the favorites, which live in the frontend's
  // localStorage, and renders the outcome.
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
            out.innerHTML = `<div class="setup-ok">${escapeHtml(t('settingsView.backupExportDone', {
              favs: (r && r.favorites) || 0, speakers: (r && r.speakers) || 0, presets: (r && r.presets) || 0,
            }))}</div>` + ((r && r.skipped && r.skipped.length)
              ? `<div class="setup-warn">${escapeHtml(t('settingsView.backupNotReached', { names: r.skipped.join(', ') }))}</div>` : '');
          }
        }
      } catch (e) {
        if (out) out.innerHTML = `<div class="setup-err">${escapeHtml(String(e))}</div>`;
      }
      bkExport.disabled = false;
    };
  }
  const bkImport = $('backupImportBtn');
  if (bkImport) {
    bkImport.onclick = async () => {
      const out = $('backupResult');
      bkImport.disabled = true;
      if (out) out.innerHTML = `<div class="muted small">${escapeHtml(t('common.loading'))}</div>`;
      try {
        const r = await ImportBackup();
        if (r && r.canceled) { if (out) out.innerHTML = ''; }
        else {
          const merged = (deps.mergeFavStations && r && typeof r.favorites === 'string' && r.favorites)
            ? deps.mergeFavStations(r.favorites) : { added: 0 };
          if (out) {
            out.innerHTML = `<div class="setup-ok">${escapeHtml(t('settingsView.backupImportDone', {
              favs: merged.added || 0, presets: (r && r.presets) || 0, speakers: (r && r.speakers) || 0,
            }))}</div>` + ((r && r.missed && r.missed.length)
              ? `<div class="setup-warn">${escapeHtml(t('settingsView.backupNotReached', { names: r.missed.join(', ') }))}</div>` : '');
          }
          deps.loadPresets && deps.loadPresets();
        }
      } catch (e) {
        if (out) out.innerHTML = `<div class="setup-err">${escapeHtml(String(e))}</div>`;
      }
      bkImport.disabled = false;
    };
  }

  // Save diagnostic logs, the same bundle the footer link saves. Surfaced in
  // Speaker Settings too because the install-timeout message points users here,
  // and the footer link is easy to miss at the very bottom of the window (#114).
  const saveLogsSettingsBtn = $('boxSaveLogsBtn');
  if (saveLogsSettingsBtn) {
    saveLogsSettingsBtn.onclick = async () => {
      saveLogsSettingsBtn.disabled = true;
      try {
        const hosts = (state.boxes || []).map(b => b && b.host).filter(Boolean);
        const res = await SaveDiagnosticBundle(hosts, true);
        if (res && res.savePath) {
          reportDone(saveLogsSettingsBtn, t('footer.saveLogsDone', { path: res.savePath, size: Math.round((res.bytes || 0) / 1024) }));
        }
      } catch (e) { reportError(saveLogsSettingsBtn, e); }
      saveLogsSettingsBtn.disabled = false;
    };
  }

  // Email support: save the diagnostic bundle, then open a pre-filled email to
  // STR support with the saved file path so the user only has to attach it.
  // mailto cannot attach a file itself (browser/OS limitation), so the body and
  // the toast both point at the saved zip. Body kept in English (it is a support
  // ticket); the button, help and toast are localized.
  //
  // The speaker check runs first, for this speaker and the ones the list shows
  // as not answering (speakercheck.js). Most support mails are about a speaker
  // that is off the network, in another network or hung, and the check names
  // that with the steps before anyone has to write. The mail stays possible
  // from the same dialog and carries what the check found.
  const emailSupportBtn = $('boxEmailSupportBtn');
  if (emailSupportBtn) {
    emailSupportBtn.onclick = async () => {
      emailSupportBtn.disabled = true;
      try {
        const checks = await runSpeakerChecks(CheckSpeaker, checkTargets(box, state.boxes));
        const found = checks.filter((r) => needsAttention(r.res));
        if (found.length) {
          const go = await confirmFor(box, t('speakerCheck.beforeReportTitle'), precheckHTML(found, settingsBoxLabel), {
            icon: null,
            calm: true,
            rich: true,
            confirmLabel: t('speakerCheck.mailAnyway'),
            confirmClass: 'btn btn-secondary',
            cancelLabel: t('common.close'),
          });
          if (!go) { emailSupportBtn.disabled = false; return; }
        }
        const hosts = (state.boxes || []).map(b => b && b.host).filter(Boolean);
        const res = await SaveDiagnosticBundle(hosts, true);
        if (res && res.savePath) {
          const subject = 'ST Reborn support request';
          // One line per speaker the check found something on, never the full
          // facts: a long mailto is cut off or refused by some mail programs.
          const body = supportMailBody(res.savePath, checks);
          try {
            // encodeURIStrict, not encodeURIComponent: Wails refuses a URL
            // carrying a bare parenthesis, and this body has one.
            BrowserOpenURL('mailto:str@sichtbar-app.de?subject=' +
              encodeURIStrict(subject) + '&body=' + encodeURIStrict(body));
          } catch {}
          reportDone(emailSupportBtn, t('settingsView.emailSupportToast', { path: res.savePath }));
        }
      } catch (e) { reportError(emailSupportBtn, e); }
      emailSupportBtn.disabled = false;
    };
  }

  // Find this speaker: HELLO and its name on its display for a few seconds.
  const identifyBtn = $('boxIdentifyBtn');
  if (identifyBtn) {
    identifyBtn.onclick = async () => {
      identifyBtn.disabled = true;
      try {
        const outcome = identifyOutcome(await IdentifyBox(box.host, box.port));
        const msg = {
          'shown': 'settingsView.identifyShownToast',
          'no-display': 'settingsView.identifyNoDisplayToast',
          'old-agent': 'settingsView.identifyOldAgentToast',
          'busy': 'settingsView.identifyBusyToast',
        }[outcome];
        if (msg) reportDone(identifyBtn, t(msg));
        else reportError(identifyBtn, t('settingsView.identifyFailed'));
      } catch (e) { reportError(identifyBtn, e); }
      // The notice holds for 5 s; a second press meanwhile would only queue.
      setTimeout(() => { identifyBtn.disabled = false; }, 3000);
    };
  }

  // Speaker reboot button. The agent decides per speaker whether this is a
  // full reboot or, where a software reboot can leave the speaker dark for
  // hours, a restart of ST Reborn alone; the confirmation says which
  // (restartspeaker.js).
  const rebootBtn = $('boxRebootBtn');
  if (rebootBtn) {
    rebootBtn.onclick = async () => {
      const restartDeps = { plan: SpeakerRestartPlan, restart: RestartSpeaker, reboot: RebootBox, isMissingBinding };
      const plan = await restartPlanFor(box, restartDeps);
      const ok = await confirmFor(box,
        t('speaker.reboot'),
        restartConfirmBody(t, plan)
      );
      if (!ok) return;
      try {
        const res = await restartSpeaker(box, restartDeps);
        reportDone(rebootBtn,
          restartDoneText(t, res, settingsBoxLabel(box), t('speaker.rebootingToast')),
          restartAgentOnly(res) ? RESTART_HINT_MS : undefined);
        // The speaker is gone for ~30 s, then trigger discovery again.
        setTimeout(deps.discoverBoxes, 35000);
      } catch (e) { reportError(rebootBtn, e); }
    };
  }

  // Remove the leftovers of a rival cloud-free SoundTouch tool (AfterTouch,
  // OpenCloudTouch) that clash with STR, and put the box's Bose cloud address
  // back to the standard one. One click, no SSH; the box-issue banner points
  // here. Rendered when the box carries such leftovers (box.conflictingMod) or
  // asks a non-standard cloud address (box.foreignCloudURL, #986), which is the
  // half that survives both a file cleanup and a factory reset.
  const rmConflictBtn = $('boxRemoveConflictBtn');
  if (rmConflictBtn) {
    rmConflictBtn.onclick = async () => {
      const mod = (box && box.conflictingMod) || '';
      const cloudOnly = !mod && !!(box && box.foreignCloudURL);
      const idleLabel = cloudOnly
        ? t('settingsView.healCloudURLBtn')
        : t('settingsView.removeConflictBtn', { mod: mod || 'AfterTouch' });
      // The flow itself lives in conflictcleanup.js, shared with the banner's
      // button (#1083).
      await runConflictCleanup(box, {
        // The outcome reports in the Maintenance card in the preview, and
        // exactly as before (toast, error dialog) in the classic layout.
        t, confirmWarn: (title, body, o) => confirmFor(box, title, body, o),
        showToast: (msg, ms) => reportDone(rmConflictBtn, msg, ms),
        showError: (e) => reportError(rmConflictBtn, e),
        removeConflictingMod: RemoveConflictingMod,
        rebootBox: RebootBox,
        restartPlan: SpeakerRestartPlan,
        rediscover: (afterMs) => {
          if (!deps.discoverBoxes) return;
          if (afterMs > 0) setTimeout(deps.discoverBoxes, afterMs);
          else deps.discoverBoxes();
        },
        setBusy: (busy) => {
          rmConflictBtn.disabled = busy;
          rmConflictBtn.textContent = busy ? t('settingsView.removeConflictRunning') : idleLabel;
        },
      });
    };
  }

  // True factory reset: wipes Bose's persistence files via SSH so
  // the speaker truly returns to OOB. Required for the Bose iOS app
  // to be able to re-onboard the speaker — Bose's hardware reset
  // (Preset 1 + Vol-) leaves NetworkProfiles.xml intact, the
  // speaker auto-rejoins its last WiFi, and the iOS app's WAC
  // discovery sees an "already configured" speaker and gives up.
  const tfrBtn = $('boxTrueFactoryResetBtn');
  if (tfrBtn) {
    tfrBtn.onclick = async () => {
      const ok = await confirmFor(box, 
        t('settingsView.trueFactoryResetConfirmTitle'),
        t('settingsView.trueFactoryResetConfirmBody', { name: box.friendlyName || box.name || box.host })
      );
      if (!ok) return;
      tfrBtn.disabled = true;
      tfrBtn.textContent = t('settingsView.trueFactoryResetRunning');
      try {
        const r = await TrueFactoryReset(box.host);
        if (r && r.ok && r.buttonReset) {
          // A speaker with its Wi-Fi in its radio chip (scm ST20/ST30,
          // Portable): only Bose's own button reset clears it, so the last
          // step is the owner's, and the speaker has not restarted.
          reportDone(tfrBtn, t('settingsView.trueFactoryResetButtonNeeded', { name: box.friendlyName || box.name || box.host }));
        } else if (resetLeftTheList(r)) {
          // Wiped and restarted: the speaker comes up in setup mode and leaves
          // the network, and the backend already forgot its entry. Drop it
          // here too, at once, so no view keeps polling a speaker that is gone
          // (2026-12-12, an ST10 listed as unreachable for good), and leave
          // its settings for the speaker list. The Bose app sets it up again,
          // and discovery then finds it as a new speaker.
          if (state.settingsReconnect && state.settingsReconnect.timer) clearTimeout(state.settingsReconnect.timer);
          state.settingsReconnect = null;
          deps.dropSpeakerEntry(box.host);
          showToast(t('settingsView.trueFactoryResetRemovedToast', { name: settingsBoxLabel(box) }));
          if (state.ui2Shell) openSpeakerListAt('');
          else deps.switchView('box');
          // Only a speaker that is really back on the network can come of
          // this: the backend's cache and saved list no longer hold it.
          setTimeout(deps.discoverBoxes, 60000);
        } else if (r && r.ok) {
          reportDone(tfrBtn, t('settingsView.trueFactoryResetDoneToast', { n: (r.wipedFiles || []).length }));
          // Speaker reboots into OOB, will not be on the LAN for a
          // while. Trigger discovery in 60 s so the UI catches it
          // when the iOS app brings it back onto <home Wi-Fi>.
          setTimeout(deps.discoverBoxes, 60000);
        } else {
          reportError(tfrBtn, t('settingsView.trueFactoryResetFailed', { msg: (r && r.message) || '?' }));
        }
      } catch (e) {
        reportError(tfrBtn, e);
      } finally {
        tfrBtn.disabled = false;
        tfrBtn.textContent = t('settingsView.trueFactoryResetBtn');
      }
    };
  }

  // Remove STR entirely and return the speaker to vanilla Bose. Unlike
  // True Factory Reset (which keeps STR installed for re-onboarding),
  // this uninstalls STR. The backend refuses while the USB stick is
  // still inserted (Bose would reinstall STR from it on the next boot),
  // so we warn about that up front and surface the stick-present case.
  const rmBtn = $('boxRemoveSTRBtn');
  if (rmBtn) {
    rmBtn.onclick = async () => {
      const ok = await confirmFor(box, 
        t('settingsView.removeSTRConfirmTitle'),
        t('settingsView.removeSTRConfirmBody', { name: box.friendlyName || box.name || box.host })
      );
      if (!ok) return;
      rmBtn.disabled = true;
      rmBtn.textContent = t('settingsView.removeSTRRunning');
      try {
        const r = await UninstallSTR(box.host);
        // incomplete: STR no longer starts and the speaker reboots into plain
        // Bose like after a full removal, but files were left behind. The
        // app follows the speaker (it IS stock now), and says what is left
        // instead of the success toast, on the panel so it stays readable.
        if (r && (r.ok || r.incomplete)) {
          state.strRemovedLeftover = r.incomplete
            ? { host: box.host, paths: (r.leftoverFiles || []).join(', ') }
            : null;
          if (r.incomplete) showToast(t('settingsView.removeSTRIncomplete', { paths: state.strRemovedLeftover.paths }));
          else showToast(t('settingsView.removeSTRDoneToast', { n: (r.removedFiles || []).length }));
          purgeSpeakerLocalState(box, state); // forget every local record of this speaker (speakerPurge.js)
          // The speaker is a stock Bose box again, by design. Do not let the
          // reconnect loop chase an agent that is gone on purpose (it ended in
          // "agent died, unplug the speaker", 2026-09-06 report): stop any
          // pending retry, show what happened, and hand Speaker Settings a
          // record that already says stock so a re-render lands on the same
          // panel until the box list carries the backend's rewritten record.
          if (state.settingsReconnect && state.settingsReconnect.timer) clearTimeout(state.settingsReconnect.timer);
          state.settingsReconnect = null;
          state.strRemovedHost = box.host;
          state.settingsBox = { ...box, kind: 'stock', version: '', build: '', port: 8090, portVerified: false, strSilent: false };
          renderSTRRemovedPanel($('settingsBody'), state.settingsBox);
          // The backend rewrote the cached record as stock; refresh the list
          // now so the Listen to music card drops the version badge at once,
          // and re-scan in 60 s once the box is back from its reboot.
          deps.discoverBoxes();
          setTimeout(deps.discoverBoxes, 60000);
          return;
        } else if (r && r.stickPresent) {
          reportError(rmBtn, t('settingsView.removeSTRStickPresent'));
        } else if (r && r.stillInstalled) {
          // Nothing effective came off: the speaker restarts with STR still
          // on it and stays the STR speaker it is in the app. Its own
          // sentence, with the paths, instead of the backend's English text
          // wrapped in "could not remove".
          reportError(rmBtn, t('settingsView.removeSTRStillInstalled', { paths: (r.leftoverFiles || []).join(', ') }));
        } else if (busyRefusalText(r && r.message)) {
          // The one-write-per-speaker guard turned the removal away: an
          // install, update or flash is still running on this speaker.
          // Nothing failed, so the plain "still busy" sentence, not "could
          // not remove" around a raw STR_BUSY error.
          reportError(rmBtn, busyRefusalText(r.message, settingsBoxLabel(box)));
        } else {
          reportError(rmBtn, t('settingsView.removeSTRFailed', { msg: (r && r.message) || '?' }));
        }
      } catch (e) {
        reportError(rmBtn, busyRefusalText(e, settingsBoxLabel(box)) || e);
      } finally {
        rmBtn.disabled = false;
        rmBtn.textContent = t('settingsView.removeSTRBtn');
      }
    };
  }
}

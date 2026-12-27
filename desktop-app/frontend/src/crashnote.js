// crashnote.js: the note after a crash ("ST Reborn crashed last time").
//
// The backend reads from the last session's log whether it ended in a crash
// (crashdetect.go). The note offers to save the diagnostic log and then opens
// a prepared mail; nothing is sent by itself. Saving or closing ends it for
// this crash.
//
// The element is #crashBanner in index.html; the UI 2.0 mount moves it into the
// shell's banner region with the others.

import { t } from './i18n/index.js';
import { encodeURIStrict, escapeAttr, escapeHtml } from './utils.js';

export function crashNoteHtml() {
  return `<div class="app-update-text"><span class="app-update-icon" aria-hidden="true">&#9888;</span><span><b>${escapeHtml(t('crashNote.title'))}</b> ${escapeHtml(t('crashNote.text'))}</span></div>`
    + `<div class="firewall-banner-actions"><button type="button" class="btn btn-primary" data-crash="save">${escapeHtml(t('footer.saveLogs'))}</button>`
    + `<button type="button" class="banner-close" data-crash="close" aria-label="${escapeAttr(t('banner.dismiss'))}" title="${escapeAttr(t('banner.dismiss'))}">&times;</button></div>`;
}

// crashMailUrl is the prepared mail. English like the other support mails: it
// is a support ticket. mailto cannot attach a file, so the body names it.
export function crashMailUrl(crash, appInfo, savePath) {
  const version = [appInfo && appInfo.version, appInfo && appInfo.build].filter(Boolean).join(' ');
  const body = 'Hi,\n\nST Reborn crashed.\n\n'
    + '(If you remember, please describe what you were doing.)\n\n'
    + '--------------------------------\n'
    + `Version: ${version}\nSystem: ${crash.system || ''}\n${crash.when ? `Crashed: ${crash.when}\n` : ''}\n`
    + `Diagnostic logs were saved to:\n${savePath}\n\n`
    + 'IMPORTANT: please attach that file to this email before sending.\n';
  // encodeURIStrict: Wails refuses a URL with a bare parenthesis.
  return `mailto:str@sichtbar-app.de?subject=${encodeURIStrict('ST Reborn crash report')}&body=${encodeURIStrict(body)}`;
}

// mountCrashNote shows the note in el when the last session crashed, and
// reports whether it did.
//   lastCrash():   the backend's answer
//   markSeen(id):  end the note for this crash
//   saveBundle():  the diagnostic export; no savePath when it was cancelled
//   appInfo():     version and build
//   openUrl(url), showToast(msg), showError(msg)
export async function mountCrashNote(el, deps) {
  let crash = null;
  try { crash = await deps.lastCrash(); } catch { return false; /* older build without the binding */ }
  if (!el || !crash || !crash.crashed) return false;
  const done = () => {
    el.classList.add('hidden');
    el.innerHTML = '';
    Promise.resolve(deps.markSeen(crash.id)).catch(() => {});
  };
  const save = async (btn) => {
    btn.disabled = true;
    try {
      const res = await deps.saveBundle();
      if (!res || !res.savePath) return; // cancelled: the offer stays
      try { deps.openUrl(crashMailUrl(crash, deps.appInfo(), res.savePath)); } catch { /* the toast names the file */ }
      deps.showToast(t('settingsView.emailSupportToast', { path: res.savePath }));
      done();
    } catch (e) {
      deps.showError(String(e));
    } finally {
      btn.disabled = false;
    }
  };
  el.setAttribute('role', 'region');
  el.setAttribute('aria-label', t('crashNote.title'));
  el.innerHTML = crashNoteHtml();
  el.classList.remove('hidden');
  el.onclick = (e) => {
    const b = e.target.closest('[data-crash]');
    if (!b) return undefined;
    if (b.dataset.crash === 'close') { done(); return undefined; }
    return save(b);
  };
  return true;
}

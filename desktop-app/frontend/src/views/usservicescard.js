// views/usservicescard.js: the Pandora & iHeartRadio section of the Music
// services view, for the selected speaker. It used to be a card in Speaker
// settings; that place now holds one line that leads here.
//
// Per service where it stands on this speaker, a login form or Disconnect,
// and outside the US the note that both only play from a US connection plus
// the opt-in switch. The section is a <details>: open on a US speaker (and on
// one whose owner switched the two on), folded elsewhere, with the heading's
// line saying where both stand either way (musicservices.js).
//
// The speaker's own clients log in and play; the password goes from the form
// to the agent and on to the speaker, and nothing here keeps it. An agent too
// old for /api/us-services, or a build without it, leaves the body out and
// the heading says the speaker did not answer.

import { $, escapeHtml, escapeAttr } from '../utils.js';
import { t } from '../i18n/index.js';
import { state } from '../state.js';
import {
  US_SERVICES, usServiceState, usServicesRegionIsUS, usServicesOptIn, usServiceStatusKey,
  usServiceCanDisconnect, usServiceNeedsLogin, agentErrorText, usDisconnectError, usConnectError,
  usConnectBlockedByOldSignIn,
} from '../usservices.js';
import { USServicesStatus, SetUSServicesOptIn, LinkMusicService, UnlinkMusicService } from '../api.js';
import { confirmFor } from './settings/shared.js';
import { noSpeakerLine, usSectionOpen, usStateLine, usTabStatus } from './musicservices.js';
import { selectService, setServiceStatus } from './mstabs.js';

// usServicesCardMarkup is the section: the heading with its state line in the
// summary, the body under it.
export function usServicesCardMarkup() {
  return `<details class="ms-service ms-fold" id="usServicesSection" aria-labelledby="usServicesTitle">
        <summary class="ms-head">
          <h3 class="ms-title" id="usServicesTitle">Pandora &amp; iHeartRadio</h3>
          <p class="ms-state" id="usServicesState">${escapeHtml(t('common.loading'))}</p>
        </summary>
        <div class="sp-card ms-body" id="usServicesCard" hidden>
          <div id="usServicesBody" class="muted small">${escapeHtml(t('common.loading'))}</div>
          <div id="usServicesMsg" class="small" role="status"></div>
          <small class="muted small">${escapeHtml(t('usServices.passwordNote'))}</small>
        </div>
      </details>`;
}

function setStateLine(text) {
  const el = $('usServicesState');
  if (el) el.textContent = text;
}

// The speaker the section last opened or folded itself for: a reread of the
// same speaker leaves the owner's own open or fold alone.
let foldedFor = '';

// openUSServicesSection opens the section and brings it into view, with the
// keyboard on its heading: the way in from the line that Speaker settings
// keeps where the card used to be. The view must be drawn already
// (switchView('spotify') draws it). Its tab is chosen first (kept for the
// session, mstabs.js), so the section is on screen.
export function openUSServicesSection() {
  const section = $('usServicesSection');
  if (!section) return;
  selectService('us', { chosen: true });
  const box = state.currentBox;
  foldedFor = box && box.host ? box.host : foldedFor;
  section.open = true;
  const summary = section.querySelector('summary');
  try { section.scrollIntoView({ block: 'start' }); } catch { /* jsdom */ }
  if (summary) summary.focus();
}

// fillUSServices reads the selected speaker's Pandora & iHeartRadio state and
// draws the section. Called on every visit of the view, after each action, and
// when a speaker is picked while the view is open.
export async function fillUSServices(box = state.currentBox) {
  const section = $('usServicesSection');
  const card = $('usServicesCard');
  const body = $('usServicesBody');
  if (!section || !body || !card) return;
  const none = noSpeakerLine(box);
  if (none) {
    setStateLine(t(none[0], none[1]));
    setServiceStatus('us', usTabStatus(null, box));
    card.hidden = true;
    return;
  }
  let status;
  try {
    status = await USServicesStatus(box.host, box.port);
  } catch {
    status = null;
  }
  if (!$('usServicesBody')) return;
  // A newer pick replaced this speaker while the read was out.
  if (state.currentBox && state.currentBox.host !== box.host) return;
  setStateLine(usStateLine(status, box, t));
  setServiceStatus('us', usTabStatus(status, box));
  if (!status) {
    card.hidden = true;
    return;
  }
  card.hidden = false;
  if (foldedFor !== box.host) {
    foldedFor = box.host;
    section.open = usSectionOpen(status);
  }
  const isUS = usServicesRegionIsUS(status);
  const optIn = usServicesOptIn(status);
  const enabled = isUS || optIn;
  const parts = [];
  if (!isUS) {
    parts.push(`<div class="setup-warn small">${escapeHtml(t('usServices.notUSNote'))}</div>
      <label style="display:block;margin:6px 0"><input type="checkbox" id="usServicesOptIn"${optIn ? ' checked' : ''} /> ${escapeHtml(t('usServices.optInLabel'))}</label>`);
  }
  if (enabled) {
    US_SERVICES.forEach(svc => {
      const st = usServiceState(status, svc.type);
      const line = t(usServiceStatusKey(st), { account: st.account, service: svc.label });
      const badge = svc.experimental ? ` <span class="exp-badge">${escapeHtml(t('settingsView.experimentalBadge'))}</span>` : '';
      const login = usServiceNeedsLogin(st)
        ? `<div class="wlan-row">
            <input type="email" autocomplete="off" id="usUser-${escapeAttr(svc.key)}" placeholder="${escapeAttr(t('usServices.emailPlaceholder'))}" aria-label="${escapeAttr(`${svc.label}: ${t('usServices.emailPlaceholder')}`)}" />
          </div>
          <div class="wlan-row">
            <input type="password" autocomplete="off" id="usPass-${escapeAttr(svc.key)}" placeholder="${escapeAttr(t('usServices.passwordPlaceholder'))}" aria-label="${escapeAttr(`${svc.label}: ${t('usServices.passwordPlaceholder')}`)}" />
            <button class="btn btn-mini btn-primary" data-usconnect="${escapeAttr(svc.key)}">${escapeHtml(t('usServices.connect'))}</button>
          </div>`
        : '';
      const disconnect = usServiceCanDisconnect(st)
        ? `<button class="btn btn-mini" data-usdisconnect="${escapeAttr(svc.key)}">${escapeHtml(t('usServices.disconnect'))}</button>`
        : '';
      const action = login + disconnect;
      parts.push(`<div class="setting-row" style="display:block;margin-top:8px">
        <div><b>${escapeHtml(svc.label)}</b>${badge}</div>
        <small class="muted small" style="display:block;margin-bottom:4px">${escapeHtml(line)}</small>
        ${action}
      </div>`);
    });
  }
  body.className = '';
  body.innerHTML = parts.join('');

  const msg = $('usServicesMsg');
  const say = (cls, text) => { if (msg) msg.innerHTML = text ? `<div class="${cls}">${escapeHtml(text)}</div>` : ''; };
  const changed = () => {
    try { document.dispatchEvent(new CustomEvent('str:usservices-changed', { detail: { host: box.host } })); } catch {}
  };
  // The speaker logs in with the service after the account call returns and
  // registers the source with STR a little later, so the card is read again
  // twice instead of claiming "ready" straight away.
  const refreshSoon = () => {
    setTimeout(() => { fillUSServices(box).catch(() => {}); changed(); }, 6000);
    setTimeout(() => { fillUSServices(box).catch(() => {}); changed(); }, 30000);
  };

  const opt = $('usServicesOptIn');
  if (opt) {
    opt.onchange = async () => {
      opt.disabled = true;
      try {
        await SetUSServicesOptIn(box.host, box.port, opt.checked);
        say('', '');
        changed();
      } catch (e) {
        say('setup-err', agentErrorText(e));
      }
      fillUSServices(box).catch(() => {});
    };
  }
  // signIn sends the typed account of one service to the speaker. A refusal
  // because the speaker still holds an older sign-in of it (#2324) comes with
  // a button that removes that one and signs in again.
  const signIn = async (key, btn) => {
    const userEl = $('usUser-' + key);
    const passEl = $('usPass-' + key);
    const user = userEl ? userEl.value.trim() : '';
    const pass = passEl ? passEl.value : '';
    if (!user || !pass) {
      say('setup-warn', t('usServices.needBoth'));
      return;
    }
    if (btn) btn.disabled = true;
    say('muted small', t('usServices.connecting'));
    try {
      await LinkMusicService(box.host, box.port, key, user, pass);
      if (passEl) passEl.value = '';
      say('setup-ok', t('usServices.connectSent'));
      refreshSoon();
    } catch (e) {
      const [msgKey, params] = usConnectError(e);
      say('setup-err', t(msgKey, params));
      if (usConnectBlockedByOldSignIn(e)) offerRemoveOld(key);
    }
    if (btn) btn.disabled = false;
  };
  const offerRemoveOld = (key) => {
    if (!msg) return;
    const btn = document.createElement('button');
    btn.className = 'btn btn-mini';
    btn.setAttribute('data-usremoveold', key);
    btn.textContent = t('usServices.removeOldSignIn');
    btn.onclick = async () => {
      const svc = US_SERVICES.find(s => s.key === key);
      const ok = await confirmFor(box, t('usServices.disconnectTitle', { service: svc ? svc.label : key }),
        escapeHtml(t('usServices.disconnectBody')));
      if (!ok) return;
      btn.disabled = true;
      try {
        await UnlinkMusicService(box.host, box.port, key);
      } catch (e) {
        const [msgKey, params] = usDisconnectError(e);
        say('setup-err', t(msgKey, params));
        return;
      }
      changed();
      // The login form is still on screen with what was typed: sign in again
      // straight away, else ask for it.
      const userEl = $('usUser-' + key);
      const passEl = $('usPass-' + key);
      if (userEl && passEl && userEl.value.trim() && passEl.value) {
        await signIn(key, body.querySelector(`[data-usconnect="${key}"]`));
      } else {
        say('setup-ok', t('usServices.oldSignInRemoved'));
      }
    };
    msg.appendChild(btn);
  };
  body.querySelectorAll('[data-usconnect]').forEach(btn => {
    btn.onclick = () => signIn(btn.getAttribute('data-usconnect'), btn);
  });
  body.querySelectorAll('[data-usdisconnect]').forEach(btn => {
    btn.onclick = async () => {
      const key = btn.getAttribute('data-usdisconnect');
      const svc = US_SERVICES.find(s => s.key === key);
      const ok = await confirmFor(box, t('usServices.disconnectTitle', { service: svc ? svc.label : key }),
        escapeHtml(t('usServices.disconnectBody')));
      if (!ok) return;
      btn.disabled = true;
      try {
        await UnlinkMusicService(box.host, box.port, key);
        say('setup-ok', t('usServices.disconnected'));
        changed();
      } catch (e) {
        const [key, params] = usDisconnectError(e);
        say('setup-err', t(key, params));
      }
      fillUSServices(box).catch(() => {});
    };
  });
}

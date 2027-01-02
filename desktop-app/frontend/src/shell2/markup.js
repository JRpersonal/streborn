// shell2/markup.js: the empty frame of the UI 2.0 preview.
//
// Only the frame is new: the sidebar, the tab row, the main pane and the
// persistent player are containers, and mount.js MOVES the existing nodes into
// them (the views, the status bar, the transport, the volume). Nothing in here
// duplicates a control the views already own, so both layouts share one DOM
// and one state.
//
// The sidebar holds the speakers and, at its foot, the way to support STR, the
// text size and the language; the navigation is the row of tabs above the page
// (nav.js). Support STR is a card of its own OUTSIDE the scroll box around the
// speakers (#ui2SideBody), so no window or text size moves it below the fold:
// Jens, 2026-12-19, the buttons had got lost again and are to be as prominent
// as the classic layout's donate rail, even where that disturbs the design.
//
// Pure: a string, so vitest can read it without a DOM.

import { t } from '../i18n/index.js';
import { escapeAttr, escapeHtml } from '../utils.js';
import { donateButtonsHTML } from '../donate.js';
import { paypalQrHTML } from '../donateqr.js';
import { cupAttrs } from '../donatecup.js';
import { NAV } from './nav.js';
import { SUBNAV, subnavIds } from './speakers/routes.js';
import { tabHTML, tabRowHTML } from '../tabrow.js';
import { rescanHTML } from './sidetools.js';
import { searchFieldHTML } from './spksearch.js';
import { SLEEP_CHOICES, choiceLabel } from '../views/settings/sleeptimermodel.js';

function navItemHTML(item) {
  const badge = item.badgeId
    ? `<span class="u-badge" id="${item.badgeId}" hidden></span>`
    : '';
  // An entry for an area (Speakers) names every view it stands for, so the
  // marking (syncShellNav) and the new-feature dots (main.js renderNavDots)
  // find it from any of them.
  const views = item.area ? ` data-views="${item.area.join(' ')}"` : '';
  // An entry that waits for a switch (the mobile app tab) starts hidden.
  const hidden = item.hidden ? ' hidden' : '';
  return `<button type="button" class="ui2-nav-item${item.small ? ' ui2-nav-item--small' : ''}" data-view="${item.view}"${views}${item.id ? ` id="${item.id}"` : ''}${hidden}>`
    + `<span class="ui2-nav-text">${escapeHtml(t(item.labelKey))}</span>${badge}</button>`;
}

function popHead(titleId, titleKey) {
  return '<div class="u-pop-head">'
    + `<span class="u-pop-title" id="${titleId}">${escapeHtml(t(titleKey))}</span>`
    + `<button type="button" class="u-btn u-btn--icon u-pop-close" aria-label="${escapeAttr(t('ui2.popover.close'))}" title="${escapeAttr(t('ui2.popover.close'))}">&times;</button>`
    + '</div>';
}

// sleepMoreHTML is the sleep timer's block in More, under the queue and the
// inputs (sleepmore.js wires it). Hidden until the speaker says it has one.
function sleepMoreHTML() {
  const choices = SLEEP_CHOICES.map((n) =>
    `<button type="button" class="u-btn u-btn--secondary ui2-sleep-choice" data-sleep-min="${n}" aria-pressed="false">${escapeHtml(choiceLabel(n, t))}</button>`).join('');
  return `<div class="ui2-more-sleep" id="ui2MoreSleep" role="group" aria-labelledby="ui2MoreSleepTitle" hidden>
    <div class="ui2-more-sleep-head">
      <span class="ui2-more-sleep-title" id="ui2MoreSleepTitle">${escapeHtml(t('sleepTimer.heading'))}</span>
      <span class="ui2-more-sleep-left" id="ui2MoreSleepLeft"></span>
    </div>
    <div class="ui2-more-sleep-choices">${choices}</div>
    <div class="ui2-more-sleep-foot">
      <label class="ui2-more-sleep-group" id="ui2MoreSleepGroupRow" hidden><input type="checkbox" id="ui2MoreSleepGroup"> <span>${escapeHtml(t('sleepTimer.group'))}</span></label>
      <button type="button" class="u-btn u-btn--secondary ui2-more-sleep-cancel" id="ui2MoreSleepCancel" hidden>${escapeHtml(t('sleepTimer.cancel'))}</button>
    </div>
    <p class="ui2-more-sleep-note" id="ui2MoreSleepNote" role="status" hidden></p>
  </div>`;
}

// speakersAreaHTML is the head of the Speakers area (speakers/index.js): the
// title, "All speakers" (the list of every speaker, with the count of
// speakers due an update), the row of its places and the slot of one
// speaker's page. It sits above the views in the main pane and shows only on
// the area's routes. The places are tabs, the same row as Music services
// (tabrow.js): the name over a short status line that speakers/index.js
// fills in (the speaker whose settings open, the groups).
export function speakersAreaHTML() {
  const tabs = SUBNAV.map((s, i) => {
    const ids = subnavIds(s.route);
    return tabHTML({
      id: ids.tab,
      cls: 'spa-sub',
      attrs: `data-route="${s.route}"`,
      controls: ids.view,
      selected: i === 0,
      nameId: ids.name,
      stateId: ids.state,
      nameHTML: escapeHtml(t(s.labelKey)),
    });
  }).join('');
  return '<div class="spa" id="ui2SpkArea" hidden>'
    + '<div class="spa-head">'
    + `<h2 class="spa-title" id="ui2SpkAreaTitle">${escapeHtml(t('ui2.speakers.title'))}</h2>`
    // Update all speakers, while speakers are due one (updateall.js): the list
    // behind "All speakers" is no longer the page the Speakers tab opens.
    + '<div class="spa-upd" id="ui2SpkUpdAll" hidden>'
    + '<button type="button" class="btn btn-primary ui2-upd-all" id="ui2SpkUpdAllBtn">'
    + '<span class="ui2-upd-all-act"></span><span class="ui2-upd-all-due"></span></button>'
    + '</div>'
    + '<button type="button" class="u-btn u-btn--secondary spa-all" id="ui2SpkAll" data-route="list">'
    + `<span class="spa-all-text">${escapeHtml(t('ui2.speakers.all'))}</span>`
    + '<span class="u-badge" id="ui2SpkAllBadge" hidden></span></button>'
    + tabRowHTML({ id: 'ui2SpkSubnav', cls: 'spa-subnav', labelledBy: 'ui2SpkAreaTitle', tabs })
    + '</div>'
    + '<div class="sps" id="ui2SpkPage" hidden></div>'
    + '</div>';
}

export function shellMarkup() {
  return `
<button type="button" class="u-skip" id="ui2Skip">${escapeHtml(t('ui2.skip'))}</button>
<div class="ui2-shell" id="ui2Shell">
  <div class="ui2-sidebar" id="ui2Sidebar">
    <div class="ui2-side-top">
      <div class="ui2-brand"></div>
      ${rescanHTML()}
    </div>
    <div class="ui2-side-body" id="ui2SideBody">
    <section class="ui2-spk" id="ui2Speakers" aria-labelledby="ui2SpkHead">
      <h2 class="u-sr-only" id="ui2SpkHead">${escapeHtml(t('ui2.side.speakers'))}</h2>
      ${searchFieldHTML()}
      <div class="ui2-spk-lists" id="ui2SpkLists"></div>
    </section>
    </div>
    <section class="ui2-support" id="ui2Support" aria-label="${escapeAttr(t('ui2.help.support'))}">
      <p class="ui2-support-head"><span class="ui2-support-cup dc-cup" ${cupAttrs()}>&#9749;</span> <span class="ui2-support-text">${escapeHtml(t('footer.donateSlogan'))}</span></p>
      <div class="ui2-donate">${donateButtonsHTML()}</div>
      ${paypalQrHTML({ hidden: true })}
    </section>
    <div class="ui2-side-bottom">
      <div class="ui2-side-update" id="ui2Version" hidden><button type="button" class="ui2-side-ver" id="ui2AppVer" title="${escapeAttr(t('banner.whatsNew'))}"></button><button type="button" class="ui2-side-ver ui2-side-logs" id="ui2SaveLogs" title="${escapeAttr(t('footer.saveLogsHint'))}">${escapeHtml(t('footer.saveLogs'))}</button><button type="button" class="ui2-update-line" id="ui2UpdateLine" hidden></button></div>
      <div class="ui2-app-settings" id="ui2AppSettings" role="group" aria-label="${escapeAttr(t('ui2.nav.appSettings'))}"></div>
    </div>
  </div>
  <nav class="ui2-tabs" id="ui2Tabs" aria-label="${escapeAttr(t('ui2.nav.label'))}">
    ${NAV.main.map(navItemHTML).join('')}
    <div class="ui2-tabs-small">${NAV.small.map(navItemHTML).join('')}</div>
  </nav>
  <div class="ui2-banners" id="ui2Banners"></div>
  <main class="ui2-main" id="ui2Main" tabindex="-1">
    <div class="ui2-main-inner" id="ui2MainInner">${speakersAreaHTML()}<div id="view-speakers" class="view hidden"></div><div id="view-help" class="view hidden"></div></div>
  </main>
  <section class="ui2-player" id="ui2Player" aria-label="${escapeAttr(t('ui2.player.label'))}">
    <div class="ui2-player-now">
      <div class="ui2-now-row">
        <div class="ui2-now-line" id="ui2NowLine"></div>
        <button type="button" class="u-btn u-btn--secondary ui2-go-source" id="ui2GoSource" hidden><span class="ui2-go-source-text"></span></button>
      </div>
    </div>
    <div class="ui2-player-transport"></div>
    <div class="ui2-player-side">
      <div class="ui2-player-more u-pop-anchor">
        <button type="button" class="u-btn u-btn--icon ui2-more-btn" id="ui2MoreBtn" aria-haspopup="dialog" aria-expanded="false" aria-controls="ui2MorePop" aria-label="${escapeAttr(t('ui2.player.more'))}" title="${escapeAttr(t('ui2.player.more'))}"><svg viewBox="0 0 24 24" width="22" height="22" fill="currentColor" aria-hidden="true"><circle cx="5" cy="12" r="2"></circle><circle cx="12" cy="12" r="2"></circle><circle cx="19" cy="12" r="2"></circle></svg></button>
        <div class="u-popover ui2-player-pop" id="ui2MorePop" role="dialog" aria-labelledby="ui2MoreTitle" hidden>
          ${popHead('ui2MoreTitle', 'ui2.player.more')}
          <div class="ui2-more-body" id="ui2MoreBody"></div>
          ${sleepMoreHTML()}
        </div>
      </div>
      <div class="ui2-player-sound">
        <div class="ui2-player-volume"></div>
        <div class="ui2-player-groupvol" id="ui2GroupVolSlot"></div>
        <div class="ui2-player-levels u-pop-anchor">
          <button type="button" class="u-btn u-btn--secondary ui2-levels-btn" id="ui2LevelsBtn" aria-haspopup="dialog" aria-expanded="false" aria-controls="ui2LevelsPop">
            <span class="ui2-output-kicker">${escapeHtml(t('ui2.player.levels'))}</span>
            <span class="ui2-output-line" dir="auto"><span class="ui2-output-text" id="ui2LevelsText"></span> <span class="ui2-output-more" id="ui2LevelsMore" dir="ltr"></span></span>
          </button>
          <div class="u-popover ui2-player-pop" id="ui2LevelsPop" role="dialog" aria-labelledby="ui2LevelsTitle" hidden>
            ${popHead('ui2LevelsTitle', 'ui2.player.levelsTitle')}
            <div class="ui2-levels-body" id="ui2LevelsBody"></div>
          </div>
        </div>
      </div>
      <div class="ui2-player-power"></div>
    </div>
    <div class="ui2-player-empty" hidden><p class="ui2-player-state-text">${escapeHtml(t('ui2.player.empty'))}</p></div>
    <p class="ui2-player-status" id="ui2PlayerStatus" role="alert"></p>
  </section>
</div>`;
}

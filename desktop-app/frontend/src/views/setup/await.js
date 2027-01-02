// views/setup/await.js: the wait between a prepared stick and the install.
// The "do this on the speaker now" panel and the watcher that works out what
// state the speaker is in and only then unlocks the install. Extracted from
// views/setup.js.

import { state } from '../../state.js';
import { $, escapeHtml, sleep, formatRemaining } from '../../utils.js';
import { t } from '../../i18n/index.js';
import { firmwareGuideMount, firmwareGuideNeeded } from '../../fwguide.js';
import { BoxInstallReachable, ProbeSetupAP, GetBoxFirmware, DiscoverBoxes, BoxAgentVersion, BrowserOpenURL } from '../../api.js';
import { deps } from './deps.js';
import { wireOutdatedFirmwareLinks } from './installhelp.js';
import { waitForBoxAfterSetup } from './install.js';
import {
  newStrRestartTracker, trackStrRestarts, markStrBackSettled, strRestartDeadline,
  stickOnStrVerdict, stickOnStrMessage, STR_RESTART_BUDGET_MS,
} from './strrestart.js';
import { onlyStrSpeakers, stockCandidateVerdict, strRestartingSince, timeoutMessageKey } from './awaitverdict.js';
import {
  markTold, newStickWatch, noStickAnywhere, noteAgent, stickHolders, strToAsk, toldRestarting,
} from './strstick.js';

// Where an owner gets an older app, to prepare a stick with an older STR.
const RELEASES_URL = 'https://github.com/JRpersonal/streborn/releases';

// How long the wait looks without finding anything it can act on.
const AWAIT_MS = 6 * 60 * 1000;

const boxName = (box) => box.friendlyName || box.name || box.model || 'SoundTouch';

// showAwaitBoxReadyPanel renders the "do this on the speaker now" instructions
// plus a confirm button that stays DISABLED while a background watcher works out
// what state the speaker is in. The button only unlocks once the speaker is
// found AND reachable for install; until then the watcher reports clearly what
// it sees, including the common "speaker booted without the stick" case, so
// users stop dropping out at this fragile step.
export function showAwaitBoxReadyPanel({ ssid, pass, html }) {
  // Render the "do this on the speaker now" instructions at the VERY END,
  // below the stick wizard and the "prepare USB stick" button (setupAwaitResult
  // sits after the </details>), not in setupResult which is ABOVE the button.
  // Otherwise the user, looking at the button they just pressed, never scrolls
  // up to see the next steps and drops out here.
  const target = $('setupAwaitResult') || $('setupResult');
  if (!target) return;
  const oldResult = $('setupResult');
  if (oldResult && target !== oldResult) oldResult.innerHTML = '';
  target.innerHTML = html +
    `<div class="setup-section setup-await-ready">` +
    `<div class="setup-ok"><b>${escapeHtml(t('setup.awaitBoxReadyTitle'))}</b></div>` +
    `<ol class="setup-await-steps">` +
    `<li>${escapeHtml(t('setup.awaitStep1'))}</li>` +
    `<li>${escapeHtml(t('setup.awaitStep2'))}</li>` +
    `<li>${escapeHtml(t('setup.awaitStep3'))}</li>` +
    `</ol>` +
    `<div class="muted small">${escapeHtml(t('setup.awaitPrecondition'))}</div>` +
    `<div class="setup-await-status" id="setupAwaitStatus"></div>` +
    `<button class="btn btn-primary" id="setupSpeakerReady" disabled>${escapeHtml(t('setup.awaitConfirmWaiting'))}</button>` +
    `</div>`;
  try { target.scrollIntoView({ behavior: 'smooth', block: 'start' }); } catch { /* older webview */ }
  // Retiring any watcher already running is not optional. This panel is reached
  // from five places, including a link inside the watcher itself, and the loop
  // only ends on ready, abort or its own six-minute deadline. Two of them alive
  // at once share one status line and one confirm button: they overwrite each
  // other's text, and the older one can unlock the button for a speaker the
  // newer one has already moved on from.
  watchGeneration++;
  watchForSpeakerReady({ ssid, pass, html, generation: watchGeneration });
}

// watchGeneration retires an earlier watcher when a new panel takes over. Only
// the newest one owns the status line and the confirm button.
let watchGeneration = 0;

// watchForSpeakerReady is the idiot-proof background watcher for the final setup
// step. It polls every ~3s and classifies the speaker into one of several plain
// states so a non-technical user always knows what to do and the install button
// only unlocks when the speaker is genuinely ready. Key cases it tells apart:
//   - still searching / stalled (speaker not on the network yet),
//   - found but just booting (grace window, do not blame the stick yet),
//   - an STR speaker restarting (discovery lists it as stock with
//     strNotRunning, or the restart tracker saw it go quiet): neutral for the
//     whole restart budget, since a stick boot takes minutes and it never
//     opens SSH (awaitverdict.js),
//   - on the network but silent (listed by discovery, :8090 never answered past
//     the grace): nothing can be said about its firmware, so say that instead of
//     repeating "still booting" for six minutes,
//   - booted WITHOUT the stick (on the network, SSH off, firmware current): the
//     most common drop-out; reseat + power-cycle and it auto-recovers,
//   - firmware too old (on the network, SSH off, firmware outdated/unparsable):
//     update via the Bose app first; a "try anyway" escape never hard-blocks,
//   - ready (SSH open) / already STR / a factory-fresh setup network,
//   - wrong/multiple speakers (a pinned target that is not the one online),
//   - the stick went into a speaker that already runs STR: it was seen running
//     STR, went away, and answers as STR again with a stick in it (#2096,
//     strrestart.js). Said plainly, in green, instead of running into the
//     "the stick wasn't read" timeout,
//   - the stick sits in a speaker that runs STR and has not restarted with it
//     (#2734, strstick.js): named at once, with what a restart would do and the
//     way to its update, which needs no stick,
//   - every speaker found runs STR and none has a stick: said after the first
//     search. Neither of the two is a failure, so neither is red, and the wait
//     goes on for as long as the panel is on screen.
// A separate 1s ticker keeps the countdown live between polls.
async function watchForSpeakerReady({ ssid, pass, html, generation }) {
  const statusEl = $('setupAwaitStatus');
  const btn = $('setupSpeakerReady');
  if (!statusEl || !btn) return;
  // mine() is false the moment a newer panel has taken over, and every write to
  // the shared status line and the shared button goes through it.
  const mine = () => generation === watchGeneration;

  const wantedHost = (state.setupTarget && state.setupTarget.box) ? state.setupTarget.box.host : '';
  const watcherStart = Date.now();
  // Six minutes, moved out while a speaker seen running STR in this wait is
  // restarting (strRestartDeadline).
  let deadline = watcherStart + AWAIT_MS;
  const strTrack = newStrRestartTracker();
  const stickWatch = newStickWatch();
  const fwCache = {}; // host -> { at, info }; firmware does not change mid-watch
  // TWO timestamps, and the difference between them is the whole point.
  //
  // firstSeenOnNetwork is when discovery first listed the speaker. It is never
  // reset while it keeps being listed, so the grace below actually elapses.
  //
  // lastAnsweredBosePort is when its :8090 last answered, which separates a
  // speaker restarting mid-watch from one that has never spoken at all. Only one
  // variable used to exist, it held the second meaning, and it was set back to 0
  // on every :8090 miss. A speaker that is listed but never answers therefore restarted
  // the 90-second grace 120 times over the six-minute budget and read "it is
  // still booting" the whole way, which is the reassuring message, while the two
  // states that carry an instruction (firmware too old, booted without the
  // stick) were reachable only by a speaker that WAS answering. The longer it
  // was broken, the calmer the screen got.
  let firstSeenOnNetwork = 0;
  let lastAnsweredBosePort = 0;
  let lastSeenState = '';
  let onlyStr = false; // the last search with a hit found only STR speakers
  let ready = false;
  let aborted = false; // a link (try-anyway / choose-different) took over

  let hintShown = ''; // the markup of the hint on screen, '' for any other text
  const setStatus = (cls, txt, extraHtml) => {
    if (!mine()) return;
    hintShown = '';
    statusEl.innerHTML = `<span class="${cls}">${escapeHtml(txt)}</span>` + (extraHtml || '');
  };

  // The 1s ticker only refreshes the countdown while we are in a searching
  // state (liveSearchKey set); other states show a steady message and issue no
  // probes from the ticker.
  let liveSearchKey = 'setup.awaitSearching';
  let ticker = setInterval(() => {
    if (!liveSearchKey) return;
    setStatus('muted small', t(liveSearchKey, { remaining: formatRemaining(deadline - Date.now()) }));
  }, 1000);
  const stopTicker = () => { if (ticker) { clearInterval(ticker); ticker = null; } };

  const getFw = async (host) => {
    const c = fwCache[host];
    if (c && (Date.now() - c.at) < 15000) return c.info;
    try { const f = await GetBoxFirmware(host); if (f && f.reachable) { fwCache[host] = { at: Date.now(), info: f }; return f; } } catch {}
    return null;
  };
  const arm = (label, onclick) => {
    if (!mine()) return;
    liveSearchKey = null; btn.textContent = label; btn.disabled = false; btn.onclick = onclick;
  };
  const handoff = () => {
    btn.disabled = true; aborted = true; stopTicker();
    // The stick is in the speaker and the wizard that wrote it is over. Folding
    // that section away puts the install panel, which sits above it, back within
    // a screen of where the user is looking. A failure that genuinely needs the
    // stick re-opens the section itself.
    const stickDetails = $('setupStickDetails');
    if (stickDetails) stickDetails.open = false;
    waitForBoxAfterSetup({ ssid, pass, html });
  };
  // The stick went into a speaker that already runs STR, which restarted with
  // it. Not an error: nothing is left to install. Whether it READ the stick is
  // the agent's stickRead, never inferred here (#2597).
  const showStickOnStr = (box, before, now, stickRead) => {
    liveSearchKey = null; lastSeenState = 'str-stick';
    const msg = stickOnStrMessage({ name: boxName(box), before, now, stickRead });
    setStatus('setup-ok', t(msg.key, msg.vars),
      `<div class="muted small">${escapeHtml(t('setup.awaitStickOnStrTakeOut'))}</div>` +
      `<div class="muted small">${escapeHtml(t('setup.awaitStickOnStrOlder'))} ` +
      `<a href="#" id="setupOlderReleases">${escapeHtml(t('setup.awaitStickOnStrOlderLink'))}</a></div>`);
    const older = $('setupOlderReleases');
    if (older) older.onclick = (e) => { e.preventDefault(); BrowserOpenURL(RELEASES_URL); };
    arm(t('setup.awaitContinueBtn'), () => {
      aborted = true;
      stopTicker();
      state.currentBox = box;
      deps.switchView('box');
    });
  };

  // A hint is no failure: plain text, drawn only when it changed, so a link in
  // it keeps the keyboard. While the panel is on screen the wait does not run
  // out on it, also not over a computer that slept; with the panel away it ends
  // like any other.
  const stayOnHint = () => {
    if (hintShown && statusEl.offsetParent !== null) deadline = Math.max(deadline, Date.now() + AWAIT_MS);
  };
  const showHint = (seen, parts, updates = {}) => {
    if (!mine()) return;
    liveSearchKey = null; lastSeenState = seen;
    const html = `<div class="setup-await-hint">${parts.map((p) => `<p>${p}</p>`).join('')}</div>`;
    if (html === hintShown) { stayOnHint(); return; }
    statusEl.innerHTML = html;
    hintShown = html;
    stayOnHint();
    statusEl.querySelectorAll('.setup-await-update').forEach((a) => {
      a.onclick = (e) => { e.preventDefault(); deps.openSpeakerUpdate(updates[a.dataset.host]); };
    });
  };
  const say = (key, vars) => escapeHtml(t(key, vars));
  // showHolders names the speakers that run STR and have the stick in them.
  const showHolders = (holders, looking = true) => {
    const parts = [];
    const updates = {};
    for (const h of holders) {
      const known = (state.boxes || []).find((b) => b && b.host === h.box.host);
      const box = { ...known, ...h.box, version: h.version };
      const due = deps.boxNeedsUpdate(box);
      updates[box.host] = box;
      const head = h.read && !due
        ? say('setup.awaitStickOnStrSame', { name: boxName(box), now: h.version })
        : say('setup.awaitStrStick', { name: boxName(box), version: h.version });
      let more = '';
      if (due) {
        more = ` ${say('setup.awaitStrStickUpdate')} <a href="#" class="setup-await-update" data-host="${escapeHtml(box.host)}">${say('ui2.side.lock.toUpdate')}</a>`;
      } else if (!h.read) more = ` ${say('setup.awaitStrStickCurrent')}`;
      parts.push(head + more);
    }
    parts.push(say(holders.some((h) => !h.read) ? 'setup.awaitStrStickRestart' : 'setup.awaitStickOnStrTakeOut'));
    if (looking) parts.push(say('setup.awaitStrStickOther'));
    showHint('str-stick-in', parts, updates);
    markTold(stickWatch, holders, boxName);
  };
  // showStickInStr takes the status line for a stick known to be in an STR
  // speaker that has not read it: that speaker waiting for its restart, or in
  // it. A search for another speaker goes on behind it.
  let holders = [];
  const showStickInStr = (now) => {
    const gone = toldRestarting(stickWatch, strTrack, now);
    if (gone) {
      deadline = Math.max(deadline, gone.downAt + STR_RESTART_BUDGET_MS);
      // Missing in one search is not a restart yet.
      if (gone.downAt === now) return true;
      liveSearchKey = null; lastSeenState = 'str-restarting';
      setStatus('muted small', t('setup.awaitStrRestarting', { name: gone.name }));
      return true;
    }
    const unread = holders.filter((h) => !h.read);
    if (unread.length) showHolders(unread);
    return unread.length > 0;
  };

  while (Date.now() < deadline && !ready && !aborted && mine()) {
    let list = [];
    try { list = (await DiscoverBoxes(4)) || []; } catch {}
    if (!mine()) break;
    onlyStr = onlyStrSpeakers(list) ?? onlyStr;

    // A speaker seen running STR that went away and answers as STR again:
    // most likely the stick went into it (#2096). Its own agent says whether
    // a stick is in and how long it has been up, so a discovery hiccup on an
    // unrelated speaker is not taken for it.
    let stickOnStr = false;
    const passAt = Date.now();
    // A hint may stand for as long as the panel is open: search less often
    // once the usual wait is over.
    const rest = async () => {
      await sleep(passAt - watcherStart < AWAIT_MS ? 3000 : 15000);
      stayOnHint();
    };
    for (const { box, before, downAt } of trackStrRestarts(strTrack, list, passAt)) {
      if (wantedHost && box.host !== wantedHost && !(box.host in stickWatch.told)) {
        markStrBackSettled(strTrack, box.host, box.version);
        continue;
      }
      let agent = null;
      try { agent = await BoxAgentVersion(box.host, box.port || 0); } catch {}
      const verdict = stickOnStrVerdict({ agent, downAt, now: Date.now() });
      if (verdict === 'ignore') markStrBackSettled(strTrack, box.host, (agent && agent.version) || box.version);
      if (verdict !== 'show') continue;
      showStickOnStr(box, before, (agent && agent.version) || box.version, agent && agent.stickRead);
      stickOnStr = true;
      break;
    }
    // What the speakers that run STR say about a stick in them (#2734).
    if (!stickOnStr) {
      const asked = await Promise.all(strToAsk(stickWatch, list, passAt).map(async (box) => {
        let agent = null;
        try { agent = await BoxAgentVersion(box.host, box.port || 0); } catch {}
        return { box, agent };
      }));
      if (!mine() || aborted) break;
      for (const { box, agent } of asked) {
        const back = noteAgent(stickWatch, box.host, agent, passAt);
        if (!back || stickOnStr || (wantedHost && box.host !== wantedHost && !(box.host in stickWatch.told))) continue;
        showStickOnStr(box, back.before, agent.version || box.version, agent.stickRead);
        stickOnStr = true;
      }
      holders = stickHolders(stickWatch, list);
    }
    if (stickOnStr) { ready = true; break; }
    deadline = strRestartDeadline(strTrack, deadline, wantedHost);

    // No target pinned: match only an STR-FREE (stock) speaker, the one we are
    // here to install. An already-STR speaker on the network is NOT the target
    // of a fresh stick setup, so it is ignored and we keep waiting for the new
    // speaker, instead of misleadingly reporting "already installed" against it.
    // (The already-STR state still fires when the user explicitly picked an STR
    // speaker as the target, i.e. wantedHost matches it.)
    const cand = wantedHost
      ? list.find(b => b && b.host === wantedHost)
      : (list.find(b => b && b.host && b.kind === 'stock' && !b.offline)
        || list.find(b => b && b.host && b.kind === 'stock'));

    // Wrong/multiple speakers: a target was pinned but is not online while other
    // speakers are. Never lock onto a different unit.
    if (wantedHost && !cand && list.some(b => b && b.host && b.host !== wantedHost && (b.kind === 'stock' || b.kind === 'str'))) {
      if (showStickInStr(passAt)) { await rest(); continue; }
      liveSearchKey = null; lastSeenState = 'wrong';
      setStatus('setup-warn', t('setup.awaitWrongSpeaker'),
        `<div><a href="#" id="setupChooseDifferent">${escapeHtml(t('setup.awaitChooseDifferent'))}</a></div>`);
      const cd = $('setupChooseDifferent');
      if (cd) cd.onclick = (e) => { e.preventDefault(); aborted = true; stopTicker(); state.setupTarget = null; showAwaitBoxReadyPanel({ ssid, pass, html }); };
      await sleep(3000); continue;
    }

    // Already runs STR. Continue must NOT re-enter the stick wait: the
    // message promises "you'll be offered an update", and the wait loop it
    // used to hand off into ignores STR speakers by design, so the button
    // greyed out and the screen sat unchanged through a silent five-minute
    // poll (field report + log, 2026-08-30). Hand over to the speaker view,
    // where the update offer actually lives.
    if (cand && cand.kind === 'str') {
      // Picked, and the stick is in it without a restart since: a stick's
      // version may be what its owner is after, so the wait goes on.
      holders = holders.filter((h) => h.box.host === cand.host);
      if (showStickInStr(passAt)) { await rest(); continue; }
      liveSearchKey = null; lastSeenState = 'str';
      setStatus('setup-ok', t('setup.awaitAlreadyStr'));
      arm(t('setup.awaitContinueBtn'), () => {
        aborted = true;
        stopTicker();
        state.currentBox = cand;
        deps.switchView('box');
      });
      ready = true; break;
    }

    // On the home network (stock).
    if (cand && cand.host) {
      const f = await getFw(cand.host);
      const model = (f && f.model) || cand.model || 'SoundTouch';
      const fw = (f && f.short) || '';
      // Discovery has it, so it is on the network; that clock starts now and
      // does not restart when :8090 blips mid-reboot.
      if (!firstSeenOnNetwork) firstSeenOnNetwork = Date.now();
      if (f) lastAnsweredBosePort = Date.now();
      let sshOk = false;
      try { sshOk = await BoxInstallReachable(cand.host); } catch {}
      // The decision itself lives in awaitverdict.js, where vitest covers it.
      const verdict = stockCandidateVerdict({
        cand, fw: f, sshOk, now: Date.now(), firstSeenOnNetwork, lastAnsweredBosePort, tracker: strTrack,
      });
      liveSearchKey = null;
      if (verdict === 'ready') {
        lastSeenState = 'ready';
        setStatus('setup-ok', t('setup.awaitFoundReady', { model }));
        arm(t('setup.awaitConfirmBtn'), handoff);
        ready = true; break;
      }
      // An STR speaker restarting, most likely reading the stick (#2096). It
      // never opens SSH, so the grace and the "started without the stick"
      // verdict below would turn red while it copies from the stick, and that
      // text tells the owner to switch it off mid-copy. When its agent answers
      // again the restart tracker above shows the green outcome.
      if (verdict === 'str-restarting') {
        lastSeenState = 'str-restarting';
        // The wait does not run out while the restart is still within its
        // budget, also for a speaker that was already quiet when it began.
        const since = strRestartingSince({ cand, tracker: strTrack, firstSeenOnNetwork });
        if (since != null) deadline = Math.max(deadline, since + STR_RESTART_BUDGET_MS);
        const name = cand.friendlyName || cand.name || model;
        setStatus('muted small', t('setup.awaitStrRestarting', { name }));
        await sleep(3000); continue;
      }
      // The stick is known to be in another speaker, one that runs STR: this
      // one did not "start without the stick". Old firmware still comes first,
      // nothing can be installed before that is done.
      if (verdict !== 'firmware' && showStickInStr(passAt)) { await rest(); continue; }
      if (verdict === 'booting') {
        lastSeenState = 'booting';
        setStatus('muted small', t('setup.awaitStillBooting'));
        await sleep(3000); continue;
      }
      // Grace elapsed, SSH still off. Three cases, and the third one used to be
      // invisible: the speaker is listed but its Bose port never answered, so
      // nothing can be said about its firmware and "still booting" is no longer
      // an honest reading after a minute and a half.
      if (verdict === 'silent') {
        lastSeenState = 'silent';
        setStatus('setup-warn', t('setup.awaitOnNetworkSilent', { model }));
        await sleep(3000); continue;
      }
      if (verdict === 'firmware') {
        // The status is re-set every pass of this loop; the guide is only
        // rendered when it is not already on screen, so a user halfway through
        // copying the update page address does not see it redrawn under them.
        const guideUp = lastSeenState === 'firmware' && statusEl.querySelector('.fw-guide');
        lastSeenState = 'firmware';
        if (!guideUp) {
          const guide = firmwareGuideNeeded(fw)
            ? `<div class="fw-update-banner">${firmwareGuideMount({
              model, moduleType: f.moduleType, variant: f.variant, current: f.firmware || fw, host: cand.host,
            })}</div>`
            : '';
          setStatus('setup-warn', t('setup.awaitFirmwareTooOld', { model, fw: fw || '?' }),
            guide + `<div><a href="#" id="setupTryAnyway">${escapeHtml(t('setup.awaitFirmwareTryAnyway'))}</a></div>`);
          wireOutdatedFirmwareLinks();
        }
        const ta = $('setupTryAnyway');
        if (ta) ta.onclick = (e) => { e.preventDefault(); handoff(); };
      } else {
        lastSeenState = 'no-stick';
        setStatus('setup-warn', t('setup.awaitBootedWithoutStick', { model }));
      }
      await sleep(3000); continue;
    }

    const stickSaid = showStickInStr(passAt);

    // Factory-fresh wireless-only speaker on its own setup network.
    if (!wantedHost) {
      let ap = null;
      try { ap = await ProbeSetupAP(); } catch {}
      if (ap && ap.found && ap.box && ap.box.host) {
        liveSearchKey = null; lastSeenState = 'setup-ap';
        setStatus('setup-ok', t('setup.awaitSetupNetwork'));
        arm(t('setup.awaitSetupNetworkBtn'), handoff);
        ready = true; break;
      }
    }

    // A search that found nobody at all leaves a hint standing.
    if (stickSaid || (hintShown && !list.length)) { await rest(); continue; }

    // Only speakers that run STR, none of them with a stick it still has to
    // read: known after one search, so it is said then, not after minutes.
    if (onlyStr && !wantedHost) {
      if (holders.length) showHolders(holders);
      else {
        showHint('only-str', [
          say('setup.awaitOnlyStr') + (noStickAnywhere(stickWatch, list) ? ` ${say('setup.awaitOnlyStrNoStick')}` : ''),
          say('setup.awaitOnlyStrNew'),
        ]);
      }
      await rest(); continue;
    }

    // Nothing on the network yet.
    liveSearchKey = (Date.now() - watcherStart) < 25000 ? 'setup.awaitSearching' : 'setup.awaitSearchingStalled';
    setStatus('muted small', t(liveSearchKey, { remaining: formatRemaining(deadline - Date.now()) }));
    await sleep(3000);
  }

  if (ready || aborted || !mine()) { stopTicker(); return; }

  // Timeout: context-aware recovery based on whether we ever saw it on the network.
  stopTicker();
  if (lastSeenState === 'str-stick-in' && holders.length) showHolders(holders, false);
  else {
    const key = timeoutMessageKey({ lastSeenState, onlyStr: onlyStr && !wantedHost });
    setStatus(key === 'setup.awaitTimeoutOnlyStr' ? '' : 'setup-warn', t(key));
  }
  btn.textContent = t('setup.awaitSearchAgain');
  btn.disabled = false;
  btn.onclick = () => { showAwaitBoxReadyPanel({ ssid, pass, html }); };
}

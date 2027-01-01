// views/music/volume.js: the volume slider of the Music view with its +/- buttons,
// wheel, mute, the stereo-pair scope and the sync from the speaker.

import { setBoxMute } from '../../api.js';
import { sameBoxIdentity } from '../../groups.js';
import { t } from '../../i18n/index.js';
import { muteAfterPress, muteView } from '../../mutebutton.js';
import { mainMuteIsGroups, pressGroupMute, setMainMutePainter } from './mainmute.js';
import { pairShownLevel, pairVolumeTarget } from '../../pairVolume.js';
import { state } from '../../state.js';
import { playerOnScreen } from '../../statusrefreshscope.js';
import { pairDisplayName } from '../../stereoNames.js';
import { WHEEL_END, WHEEL_MIN_STEP_MS, WHEEL_START } from '../../sliderwheel.js';
import { $, getBoxLabel, showToast } from '../../utils.js';
import { setHTMLIfChanged } from '../../domwrite.js';
import { setSpeakerVolume, speakerLevels } from '../../speakervolume.js';
import { markStepsBusy, showVolumeValue } from './volumestep.js';
import { scheduleWakeVolumeRereads } from './wakevolume.js';

// Filled by mountVolume once #view-box exists.
export let musicVolEl = null;
// Filled by mountVolume once #view-box exists.
export let musicVolValEl = null;

// Stereo pair volume (idea #1093, logic in pairVolume.js). While the selected
// speaker is half of a live pair, this slider moves BOTH halves and carries the
// pair's name, the way the phone remote's "Pair" scope does. Everything else
// (a single speaker, a member of an ordinary multiroom group) keeps the slider
// moving the selected speaker alone; a group has its own panel for the rest.
//
// The slider shows what speakerlevels.js knows of the speaker, and follows every
// level any slider sends to it: turned down from 40 to 25 with the group, it
// used to stand at 40 and one press on - sent 39.
//
// musicAt is the level the slider was last put at, for a pair's relative move.
let musicAt = 0;
// musicHeld is a pointer or a wheel gesture on the slider, from its start to its
// end. (state.musicVolBusy ends already when the pointer leaves the slider.)
let musicHeld = false;
// musicPointer is the pointer alone: then the slider says a level outright, while
// a key or a wheel notch is a press on - or +.
let musicPointer = false;

// musicVolUserAt is when the user last sent a level with the slider, its +/-
// buttons or the wheel (sendMusicVolume). The re-reads after a wake leave a
// level the user set since alone (rereadMusicVolumeAfterWake).
let musicVolUserAt = 0;
// The halves of a pair go through the same per-speaker throttle.
export const pairSetVolume = setSpeakerVolume;
state.desiredPairLevels = null;

export function currentPairTarget() {
  return pairVolumeTarget(state.currentBox, state.zoneLive, state.boxes);
}

// renderVolumeScope names the pair next to the slider while the slider acts on
// a pair, and puts the plain volume label back otherwise. The name is the one
// the speaker list frames the pair with, so the two always agree.
function renderVolumeScope(target = currentPairTarget()) {
  const lbl = $('musicVolumeScope');
  const wrap = musicVolEl ? musicVolEl.closest('.volume-control') : null;
  const name = target ? (pairDisplayName(target.pair, () => renderVolumeScope()) || t('multiroom.stereoHeading')) : '';
  if (lbl) {
    lbl.textContent = name;
    lbl.title = name ? t('controls.pairVolumeTitle', { name }) : '';
    lbl.classList.toggle('hidden', !target);
  }
  if (wrap) wrap.classList.toggle('is-pair', !!target);
  if (musicVolEl) {
    musicVolEl.setAttribute('aria-label', target ? t('controls.pairVolumeLabel', { name }) : t('controls.volume'));
    // UI 2.0 turns the slider with the wheel or the touchpad without a click
    // first (sliderwheel.js), so its hint says so; the classic one keeps its.
    const hint = state.ui2Shell ? t('ui2.slider.wheelHint') : t('controls.volumeWheelHint');
    musicVolEl.title = target ? t('controls.pairVolumeTitle', { name }) + '\n' + hint : hint;
  }
  return target;
}

// The speakers this slider moves: the selected one, or both halves of its pair.
function musicBoxes(box = state.currentBox, target = currentPairTarget()) {
  if (target) return target.halves;
  return box ? [box] : [];
}

// musicLevel is what the slider shows: the speaker's level, or a pair's louder
// half, because that is how loud the room is.
const musicLevel = (boxes = musicBoxes()) => speakerLevels.loudest(boxes.map((b) => b.host));

// paintMusicVolume puts the slider where the speaker is, unless it is held.
function paintMusicVolume() {
  if (!musicVolEl || state.musicVolBusy || musicHeld) return;
  const v = musicLevel();
  if (v === null) return;
  musicAt = v;
  if (musicVolEl.value !== String(v)) musicVolEl.value = String(v);
  showVolumeValue(musicVolValEl, String(v), t);
}
speakerLevels.onChange((host, cause) => {
  if (!musicBoxes().some((b) => b.host === host)) return;
  // A read leaves a level the user just set alone for a moment.
  if (cause === 'read' && Date.now() < (state.musicVolUntil || 0)) return;
  paintMusicVolume();
});
speakerLevels.onWait(() => markStepsBusy([$('volDown'), $('volUp')], musicBoxes().some((b) => speakerLevels.waits(b.host))));

// A speaker that did not say its level, or did not take one, is named: the press
// did nothing there. Several at once share one note.
const silent = new Set();
speakerLevels.onSay((host) => {
  // The slider goes back to where the speaker is with the next read.
  if (musicBoxes().some((b) => b.host === host)) state.musicVolUntil = 0;
  if (!silent.size) {
    setTimeout(() => {
      const names = [...silent].map((h) => getBoxLabel((state.boxes || []).find((b) => b && b.host === h) || { host: h }));
      silent.clear();
      showToast(t('controls.volumeNoAnswer', { name: names.join(', ') }));
    }, 100);
  }
  silent.add(host);
});

// noteMoved keeps what the user set, for a speaker that wakes to another level
// (play.js).
function noteMoved(target, host, v) {
  musicVolUserAt = Date.now();
  if (!target) {
    state.desiredVolume = v;
    state.desiredPairLevels = null;
    return;
  }
  const levels = {};
  for (const b of target.halves) {
    const at = b.host === host ? v : speakerLevels.level(b.host);
    if (typeof at === 'number') levels[b.host] = at;
  }
  state.desiredVolume = pairShownLevel(levels);
  state.desiredPairLevels = { key: target.key, levels };
}

// moveMusicVolume is the slider at pct. One speaker is set to that level. A pair
// moves by as much as the slider did, so its balance stays as the user set it.
function moveMusicVolume(box, pct) {
  const target = currentPairTarget();
  const from = musicAt;
  const by = pct - from;
  musicAt = pct;
  if (!by && (target || !musicPointer)) return;
  if (!target) {
    speakerLevels.slide(box, from, pct, {
      pointer: musicPointer,
      still: () => sameBoxIdentity(state.currentBox, box),
      moved: (v) => noteMoved(null, box.host, v),
    });
    return;
  }
  for (const b of target.halves) {
    if (pct === 0) {
      noteMoved(target, b.host, 0);
      speakerLevels.zero(b, by);
    } else {
      speakerLevels.shift(b, by, {
        drag: musicHeld,
        group: true,
        still: () => sameBoxIdentity(state.currentBox, box),
        moved: (v) => noteMoved(target, b.host, v),
      });
    }
  }
}

// stepVolume is one press on - or +, or one wheel notch in the classic layout.
function stepVolume(by) {
  const box = state.currentBox;
  if (!box || !musicVolEl || state.musicVolBusy || musicHeld) return;
  const target = currentPairTarget();
  const boxes = musicBoxes(box, target);
  // At the end of the scale already: a pair would only lose its distance.
  if (target && boxes.every((b) => speakerLevels.isFresh(b.host)) && musicLevel(boxes) === (by < 0 ? 0 : 100)) return;
  for (const b of boxes) {
    speakerLevels.shift(b, by, {
      group: !!target,
      still: () => sameBoxIdentity(state.currentBox, box) && !musicHeld,
      moved: (v) => {
        liftMuteForVolumeGesture();
        state.musicVolUntil = Date.now() + 1200;
        noteMoved(target, b.host, v);
      },
    });
  }
}

// readMusicVolume reads what the slider shows: the selected speaker, and on a
// pair both halves. It answers the selected speaker's settings (for mute), or
// null. The levels go to speakerlevels.js.
async function readMusicVolume(box) {
  const target = renderVolumeScope();
  const answers = await Promise.all(musicBoxes(box, target).map(async (b) => [b, await speakerLevels.read(b)]));
  const own = answers.find(([b]) => sameBoxIdentity(b, box));
  return own ? own[1].data : null;
}

// Mute, which STR could not do at all until a user asked for it and pointed at
// this very symbol. It is the speaker's own MUTE key, not a volume pulled to
// zero and remembered here: the box's remote and its physical buttons set the
// same flag, so they and this icon always agree, and closing the app loses
// nothing that would have to be restored.
// Filled by mountVolume once #view-box exists.
let volMuteEl = null;
// muteUntil holds the 2 s status poll off for a moment after a press, exactly
// as the slider does. The speaker needs a round trip before it reports the new
// state, and a poll landing in that gap would flip the icon back, which reads
// as a button that does not work.
state.muteUntil = 0;
// renderMuteState draws what the SPEAKER says, not what we last clicked.
// labelKey names the button for the group instead (paintMainMute).
function renderMuteState(muted, labelKey) {
  if (!volMuteEl) return;
  const v = muteView(muted);
  // Only on a change: the status poll calls this every few seconds
  // (domwrite.js, #2227).
  setHTMLIfChanged(volMuteEl, v.glyph);
  volMuteEl.setAttribute('aria-pressed', v.pressed ? 'true' : 'false');
  const label = t(labelKey || v.labelKey);
  volMuteEl.setAttribute('aria-label', label);
  volMuteEl.title = label;
  volMuteEl.classList.toggle('is-muted', v.pressed);
}
// The group's mute on this button (#2113): in UI 2.0, beside the group
// slider, a press mutes every speaker and the glyph shows the group
// (mainmute.js). group.js decides when, and paints the group's state through
// the painter registered here.
setMainMutePainter((muted) => renderMuteState(muted, muted ? 'group.unmuteAll' : 'group.muteAll'));

// Moving the volume while the speaker is muted means "I want to hear this".
//
// The firmware does not draw that conclusion. Measured on a speaker: mute, then
// PUT a volume, and it answers vol=6 muteenabled=true. So the slider moves, the
// number changes, and nothing comes out, which reads as an app that does not
// work rather than as a speaker that is doing exactly what it was told.
//
// Lifting it here rather than in the agent is deliberate. The agent cannot tell
// a person reaching for the slider from STR re-asserting a level after a wake,
// and the second one must not undo a mute somebody meant. At this end the
// gesture is the evidence.
function liftMuteForVolumeGesture() {
  const box = state.currentBox;
  if (!box || !volMuteEl) return;
  // The button shows the group then; the group slider lifts its own mute.
  if (mainMuteIsGroups()) return;
  if (volMuteEl.getAttribute('aria-pressed') !== 'true') return;
  // Drawn first, which also disarms this for the rest of the drag: a slider
  // sends an event per pixel and this must fire once, not forty times.
  renderMuteState(false);
  state.muteUntil = Date.now() + 1500;
  setBoxMute(box, false).then((res) => {
    if (!sameBoxIdentity(state.currentBox, box)) return;
    renderMuteState(muteAfterPress(res, false));
  }).catch(() => {});
}

// Drag-busy + grace period so the 2 s periodic refresh in
// refreshStatus does not yank the thumb out from under the user
// while they are wischen. musicVolUntil is the timestamp at which
// auto-refresh is allowed to take over again after a release.
state.musicVolBusy = false;
state.musicVolUntil = 0;

// syncMusicTabVolumeFromBox refreshes the music-tab slider so
// hardware-button volume changes on the box (or any other client
// changing the volume out from under us) show up here within ~2 s.
// Called from refreshStatus on every poll. Cheap to call: BoxSettings
// caches well on the agent side.
export async function syncMusicTabVolumeFromBox() {
  const box = state.currentBox;
  if (!box || !musicVolEl) return;
  // Only while the slider is on screen: the Music tab, or the UI 2.0
  // persistent player in another view.
  if (!playerOnScreen({ view: state.view, persistentPlayer: !!state.ui2Shell, otaInProgress: !!state.otaInProgress })) return;
  if (state.musicVolBusy) return;
  if (Date.now() < (state.musicVolUntil || 0)) return;
  // A speaker that takes seconds to answer still reports the level from before
  // the write, and painting it sent the thumb back to a level the drag had
  // only passed through (#2929).
  if (musicBoxes().some((b) => setSpeakerVolume.touchedSince(Date.now() - 1200, b.host))) return;
  try {
    // On a stereo pair this reads both halves (readMusicVolume).
    const data = await readMusicVolume(box);
    // Guard against a box switch while the request was in flight.
    if (!sameBoxIdentity(state.currentBox, box)) return;
    // Mute on its own guard: it has to follow the speaker's own remote and
    // buttons, and it must still update on a speaker whose volume the poll is
    // holding off or whose level has not changed.
    if (data && Date.now() >= (state.muteUntil || 0) && !mainMuteIsGroups()) {
      renderMuteState(data.muted);
    }
  } catch {}
}

// rereadMusicVolumeAfterWake reads box's level again a few seconds after a
// play switched it on, so the slider shows the level the agent put back (the
// start volume, say) instead of the one from before standby (#2181,
// wakevolume.js). A level the user set meanwhile is left alone.
export function rereadMusicVolumeAfterWake(box) {
  if (!box) return;
  scheduleWakeVolumeRereads({
    stillCurrent: () => sameBoxIdentity(state.currentBox, box),
    touchedSince: (since) => musicVolUserAt >= since,
    read: () => { syncMusicTabVolumeFromBox(); },
  });
}

// loadMusicTabVolume fetches the current volume on a tab switch so
// the slider position is in sync.
export async function loadMusicTabVolume() {
  const box = state.currentBox;
  if (!box || !musicVolEl) return;
  // Until it answers: what is known of this speaker, not the one before.
  paintMusicVolume();
  try {
    const data = await readMusicVolume(box);
    // Guard against a box switch while the request was in flight: two quick
    // speaker clicks race their replies.
    if (!sameBoxIdentity(state.currentBox, box)) return;
    if (musicLevel() === null && !state.musicVolBusy) {
      musicAt = 0;
      musicVolEl.value = '0';
      showVolumeValue(musicVolValEl, '--', t);
    }
    paintMusicVolume();
    if (data && !mainMuteIsGroups()) renderMuteState(data.muted);
  } catch {}
}

// syncVolumeScopeOnZoneLive is the zone-poll hook main.js registers: a pair
// formed or undone while its half is selected switches the music slider
// between pair and single speaker without waiting for a speaker click. When
// the pair shows up after the slider was filled (the zone poll lands after
// the speaker's own settings), read both halves straight away rather than at
// the next status poll, so the slider reads the pair before it is touched.
export function syncVolumeScopeOnZoneLive() {
  const target = renderVolumeScope();
  if (!target) return;
  paintMusicVolume();
  if (target.halves.some((b) => speakerLevels.level(b.host) === null)) syncMusicTabVolumeFromBox();
}

// mountVolume attaches the handlers that used to be wired at module scope in
// main.js, once #view-box exists (called from mountMusicView).
export function mountVolume() {
  musicVolEl = $('musicVolume');
  musicVolValEl = $('musicVolumeVal');

  volMuteEl = $('volMute');

  if (volMuteEl) {
    volMuteEl.onclick = async () => {
      const box = state.currentBox;
      if (!box) return;
      if (mainMuteIsGroups()) { pressGroupMute(); return; }
      // Optimistic: the speaker takes a moment to answer, and a button that
      // looks dead for half a second gets pressed a second time.
      const want = volMuteEl.getAttribute('aria-pressed') !== 'true';
      renderMuteState(want);
      state.muteUntil = Date.now() + 1500;
      volMuteEl.disabled = true;
      try {
        const res = await setBoxMute(box, want);
        // A speaker switch mid-flight would otherwise paint the old speaker's
        // answer onto the new one.
        if (!sameBoxIdentity(state.currentBox, box)) return;
        // The speaker has the last word. Our guess only filled the gap, and if
        // it could not be reached the icon must go back rather than lie.
        renderMuteState(muteAfterPress(res, want));
      } finally {
        volMuteEl.disabled = false;
      }
    };
  }

  if (musicVolEl) {
    // Live-update during drag: each input event throttles a
    // SetBoxVolume call so the user sees the level move on the
    // speaker WHILE they wipe, not only on release. The throttle
    // collapses bursts so the box's tiny HTTP server never has more
    // than one volume PUT in flight at a time.
    musicVolEl.oninput = () => {
      showVolumeValue(musicVolValEl, musicVolEl.value, t);
      const box = state.currentBox;
      if (!box) return;
      liftMuteForVolumeGesture();
      moveMusicVolume(box, parseInt(musicVolEl.value, 10));
    };
    // Keyboard arrows fire only `change`, not `input`, so we still
    // dispatch on change as a safety net for that path.
    musicVolEl.onchange = () => {
      const box = state.currentBox;
      if (!box) return;
      liftMuteForVolumeGesture();
      moveMusicVolume(box, parseInt(musicVolEl.value, 10));
    };
    // pointerdown/up flag is the most reliable cross-device drag
    // signal. Keyboard arrows fire only `change`, which is already
    // wired above, so the busy flag is unnecessary there. Add a
    // ~1.2 s grace period after release so the network round-trip
    // to the box (and its own state update) does not race with us.
    //
    // An old level is read when the slider is grabbed, so a pair moves from
    // where its halves are.
    const beginBusy = () => {
      state.musicVolBusy = true;
      musicHeld = true;
      musicAt = parseInt(musicVolEl.value, 10) || 0;
      musicBoxes().forEach((b) => { if (!speakerLevels.isFresh(b.host)) speakerLevels.read(b); });
    };
    const endBusy = () => {
      if (musicHeld) {
        musicHeld = false;
        speakerLevels.release();
      }
      state.musicVolBusy = false;
      state.musicVolUntil = Date.now() + 1200;
      if (!musicBoxes().some((b) => speakerLevels.waits(b.host))) paintMusicVolume();
    };
    // Let go beside the slider, only the window hears it.
    musicVolEl.addEventListener('pointerdown', () => {
      beginBusy();
      musicPointer = true;
      const letGo = () => {
        musicPointer = false;
        window.removeEventListener('pointerup', letGo);
        window.removeEventListener('pointercancel', letGo);
        endBusy();
      };
      window.addEventListener('pointerup', letGo);
      window.addEventListener('pointercancel', letGo);
    });
    musicVolEl.addEventListener('pointerleave', () => {
      if (!state.musicVolBusy) return;
      state.musicVolBusy = false;
      state.musicVolUntil = Date.now() + 1200;
    });
    // A wheel or touchpad gesture in UI 2.0 (sliderwheel.js) is held like a
    // drag: the status poll keeps its hands off the thumb while it runs and
    // for the same grace period after it ends.
    musicVolEl.addEventListener(WHEEL_START, beginBusy);
    musicVolEl.addEventListener(WHEEL_END, endBusy);

    // Precise stepping: the +/- buttons and the mouse wheel both nudge the volume
    // by exactly one (stepVolume).
    const volDown = $('volDown');
    const volUp = $('volUp');
    // Focusing the slider on a button press also arms the wheel gesture below, so
    // a user can click "+" once and then keep scrolling to fine-tune.
    if (volDown) volDown.onclick = () => { musicVolEl.focus(); stepVolume(-1); };
    if (volUp) volUp.onclick = () => { musicVolEl.focus(); stepVolume(1); };

    // Mouse wheel over the slider adjusts the volume, but ONLY while the slider is
    // focused (the user clicked it or used the +/- buttons). Passively scrolling
    // the page with the cursor merely passing over the slider must never change
    // the volume: that accidental blast is exactly what we are guarding against.
    // When not engaged we do not preventDefault, so the page scrolls as usual.
    // Rate-limited to one step per notch so a fast flick moves one at a time, at
    // the rate cap UI 2.0's sliders share (sliderwheel.js WHEEL_MIN_STEP_MS).
    let volWheelAt = 0;
    musicVolEl.addEventListener('wheel', (e) => {
      // UI 2.0 hands every slider's wheel to sliderwheel.js (shell2/mount.js),
      // which also takes a touchpad and the horizontal axis.
      if (state.ui2Shell) return;
      if (document.activeElement !== musicVolEl) return;
      e.preventDefault();
      const now = Date.now();
      if (now - volWheelAt < WHEEL_MIN_STEP_MS) return;
      volWheelAt = now;
      stepVolume(e.deltaY < 0 ? 1 : -1);
    }, { passive: false });
  }
}

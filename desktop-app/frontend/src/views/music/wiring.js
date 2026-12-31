// views/music/wiring.js: the static transport handlers of the Music view (refresh,
// pause/stop, track and queue buttons, the title-swap toggle, the stream
// source fold). Attached once by mountWiring.

import { EventsOn, QueueNext, QueuePrev, QueueRepeat, QueueServerAlive, QueueShuffle, SetStreamTitleSwap } from '../../api.js';
import { playButtonAction } from '../../playbutton.js';
import { clearForAliveServer, MEDIA_SERVER_ALIVE_EVENT } from '../../serveralive.js';
import { renderPresets } from './presettiles.js';
import { state } from '../../state.js';
import { $, clearNoticeDismissal, showError } from '../../utils.js';
import { streamSourceOpened } from '../streamsource.js';
import { deps } from './deps.js';
import { action, loneRepeatOn, mountTrackSeek, queueAction, refreshQueue, renderNowPlayingBar, spotifyPlayModeAction, spotifyPlayModesOn } from './nowplaying.js';
import { nextRepeat } from '../../playmodeinuse.js';
import { pressPlayerThumb } from '../../savedsongs/thumb.js';

// tellSpeakersServerAlive passes a returning music server on to every STR
// speaker, so a queue it ended stops saying "music server not responding" in
// the app and on the phone page (#1890). The event is already gated to one per
// server per 30 s in the backend; a failure (an older agent) changes nothing.
function tellSpeakersServerAlive(ev) {
  const location = (ev && ev.location) || '';
  if (!location) return;
  const boxes = (state.boxes || []).filter(b => b && b.kind !== 'stock' && b.host);
  Promise.allSettled(boxes.map(b => QueueServerAlive(b.host, b.port, location)))
    .then(() => {
      if (state.queue && state.queue.lastEnd && state.queue.lastEnd.reason === 'server_gone') refreshQueue();
    });
}

// mountWiring attaches the handlers that used to be wired at module scope in
// main.js, once #view-box exists (called from mountMusicView).
export function mountWiring() {
  // A music server that announces itself again clears the red "not
  // answering" mark of its keys (#1890, serveralive.js).
  try {
    EventsOn(MEDIA_SERVER_ALIVE_EVENT, (ev) => {
      const cleared = clearForAliveServer(state.presetErrors, state.presetServerOff, state.presets, ev);
      if (cleared.length > 0) renderPresets();
      tellSpeakersServerAlive(ev);
    });
  } catch { /* no Wails runtime (tests, plain browser): nothing to hear */ }

  // The SiriusXM server's stations, read when the fold opens (shown only
  // once an address is set up in Music services, streamsource.js).
  $('streamSourceDetails').addEventListener('toggle', streamSourceOpened);

  // The refresh button also re-asks whether a newer app exists, and forgets any
  // earlier dismissal while doing so. Until now the app version was only checked
  // 8 s after start and then every 12 hours, so a user who had put the notice
  // away, or who moved back to an older build, had no way to be offered the
  // update again and pressing refresh appeared to do nothing at all (discussion
  // #597: "How do I force it to check for updates?"). Somebody pressing refresh
  // is asking, so a stored "not now" must not answer for them.
  $('refreshBtn').onclick = () => {
    try { clearNoticeDismissal('appUpdate'); deps.checkAppUpdate(); } catch {}
    deps.discoverBoxes();
  };

  // A STOPPED stream resumes too. Only a paused one counted, so after Stop the
  // button still read Pause and sent pause to a transport that had already
  // stopped: nothing happened and there was no way back to the music. Same fault,
  // same fix as the phone remote.
  //
  // A speaker in standby or with nothing loaded gets the third press: wake it
  // and bring back what it played last, like the Play key of the Bose remote
  // (#1920, playbutton.js).
  $('pauseBtn').onclick = () => action(playButtonAction(state.nowPlayState, state.nowSource, !!(state.currentBox && state.currentBox.offline)));
  // "Artist and title are the wrong way round for this station": the agent keeps
  // the flag per station and answers with the corrected live title, so the line
  // above flips at once instead of with the next song.
  $('titleSwapToggle').onchange = async (e) => {
    const box = state.currentBox;
    if (!box) return;
    const want = !!e.target.checked;
    try {
      const title = await SetStreamTitleSwap(box.host, box.port, want);
      if (state.currentBox !== box) return;
      state.nowTitleSwapped = want;
      if (title) state.nowTitle = title;
    } catch (err) {
      e.target.checked = !want;
      showError(err);
    }
    renderNowPlayingBar();
  };

  $('stopBtn').onclick = () => action('stop');
  // A click on the progress bar jumps inside a music-library track (#1207).
  mountTrackSeek();
  // Track skip for a Spotify playlist (the DLNA folder queue has its own controls
  // in #queueControls). The agent's /api/next//api/prev are source-aware.
  $('trackNextBtn').onclick = () => action('next');
  $('trackPrevBtn').onclick = () => action('prev');
  // The player's 👍 keeps the radio or library song that plays, or takes it
  // back out of the saved songs (#2686).
  const saveSongBtn = $('saveSongBtn');
  if (saveSongBtn) saveSongBtn.onclick = () => pressPlayerThumb();

  // Queue transport controls (DLNA folder play queue). Each fires its action and
  // then a quick GetQueue refresh so the indicator and toggle states catch up
  // before the next status poll.
  $('queuePrevBtn').onclick = () => queueAction(QueuePrev);
  $('queueNextBtn').onclick = () => queueAction(QueueNext);
  // While a Spotify playlist plays, the same two buttons ask the speaker's
  // engine to switch its shuffle and step its repeat (#2058).
  $('queueShuffleBtn').onclick = () => {
    if (spotifyPlayModesOn()) { spotifyPlayModeAction('shuffle'); return; }
    const on = !(state.queue && state.queue.shuffle);
    queueAction((h, p) => QueueShuffle(h, p, on));
  };
  $('queueRepeatBtn').onclick = () => {
    if (spotifyPlayModesOn()) { spotifyPlayModeAction('repeat'); return; }
    const cur = (state.queue && state.queue.repeat) || 'off';
    // A single track steps between off and Repeat-one only (#2376).
    const nextMode = nextRepeat(cur, loneRepeatOn());
    queueAction((h, p) => QueueRepeat(h, p, nextMode));
  };
}

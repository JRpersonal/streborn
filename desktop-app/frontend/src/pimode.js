// pimode.js: puts the Pi speaker's limits on the page. The STR Raspberry Pi
// speaker (internal/pispeaker) has no hardware keys: html.pi-no-keys hides the
// key grid, the "Save to key" buttons and the key controls (style.css,
// views/music/ui2radio.css), and the Speakers page drops the Keys and alarms
// tab (shell2/speakers/routes.js speakerTabs).
import { state } from './state.js';
import { boxIsPi } from './boxstate.js';

// syncPiMode marks the page while the controlled speaker is a Pi speaker.
// Called whenever the controlled speaker or its record changes: selectBox,
// applyBoxList, bootFromCache and renderPresets.
export function syncPiMode() {
  if (typeof document === 'undefined' || !document.documentElement) return;
  document.documentElement.classList.toggle('pi-no-keys', boxIsPi(state.currentBox));
}

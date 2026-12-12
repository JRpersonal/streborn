// Discussion #1587 follow-up: the Spotify page's "Saved on key 4" result
// latched like the other green confirmations did. It now leaves after a few
// seconds (feedback.js fadeOk); a note or a failure stays. The result line may
// hold the keyboard (the Save button is disabled after a save), so when it
// leaves the focus goes to the key the playlist was saved on, never to the
// page body. Checked without a DOM: the card is a stand-in.
import { describe, it, expect } from 'vitest';
import { srcOf } from '../test/source.js';
import { resultFocusTarget } from './spotifyui2.js';

// A card whose querySelector answers the selectors it was given.
function fakeCard(found) {
  return { querySelector: (sel) => found[sel] || null };
}

describe('resultFocusTarget', () => {
  const keyEl = { id: '', name: 'key 4' };
  const saveEl = { id: 'sp2Save' };
  const titleEl = { id: 'sp2KeysTitle' };

  it('is the key the playlist was saved on', () => {
    const card = fakeCard({ '.sp2-key[data-slot="4"]:not([disabled])': keyEl, '#sp2Save:not([disabled])': saveEl, '#sp2KeysTitle': titleEl });
    expect(resultFocusTarget(card, 4)).toBe(keyEl);
  });

  it('falls back to the Save button, then to the card heading', () => {
    expect(resultFocusTarget(fakeCard({ '#sp2Save:not([disabled])': saveEl, '#sp2KeysTitle': titleEl }), 8)).toBe(saveEl);
    expect(resultFocusTarget(fakeCard({ '#sp2KeysTitle': titleEl }), 8)).toBe(titleEl);
  });

  it('has nothing without a card', () => {
    expect(resultFocusTarget(null, 4)).toBe(null);
  });
});

describe('the save result fades', () => {
  it('a save and a move onto the key both fade, through the app-wide helper', () => {
    const save = srcOf('saveToChosenKey');
    expect(save).toContain('fadeSaveResult(key, result, slot);');
    expect(save).toContain('fadeSaveResult(key, movedResult, slot);');
    const fade = srcOf('fadeSaveResult');
    // Only a success, only while it is still the card's result.
    expect(fade).toContain('fadeOk(result.tone, () => results.get(key) === result, () => {');
    expect(fade).toContain('results.delete(key);');
  });

  it('gives the keyboard a place before the focused line is gone', () => {
    const fade = srcOf('fadeSaveResult');
    expect(fade).toContain('const hadFocus = !!res && document.activeElement === res;');
    expect(fade.indexOf('hadFocus')).toBeLessThan(fade.indexOf('paintKeys(true);'));
    expect(fade).toContain('resultFocusTarget($(\'sp2Keys\'), slot)');
    expect(fade).toContain('target.focus();');
  });

  it('the result line stays a live region, an alert for a failure', () => {
    const html = srcOf('resultHTML', { file: 'views/spotifyui2.js' });
    expect(html).toContain('role="status" aria-live="polite"');
    expect(html).toContain("r.tone === 'error' ? 'role=\"alert\"'");
  });
});

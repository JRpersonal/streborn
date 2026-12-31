// The Library opened before the first speaker search has ended: on a computer
// whose VPN blocks the search for music servers it stayed empty.
import { describe, it, expect } from 'vitest';
import { firstSpeakersRescan, runningSpeakers, typingIn } from './libraryrescan.js';
import { srcOf, fileSource } from './test/source.js';

function library(over = {}) {
  const lib = { open: true, empty: true, typing: false, flight: null, scans: 0, ...over };
  lib.after = firstSpeakersRescan({
    isOpen: () => lib.open,
    isEmpty: () => lib.empty,
    isTyping: () => lib.typing,
    inFlight: () => lib.flight,
    scan: async () => { lib.scans++; },
  });
  return lib;
}

describe('the rescan after the first speaker search', () => {
  it('searches again when the Library is open and empty', async () => {
    const lib = library();
    expect(await lib.after(2)).toBe(true);
    expect(lib.scans).toBe(1);
  });

  it('happens once, however many speaker searches follow', async () => {
    const lib = library();
    await lib.after(2);
    await lib.after(2);
    await lib.after(3);
    expect(lib.scans).toBe(1);
  });

  it('waits for a search that found a speaker to ask', async () => {
    const lib = library();
    await lib.after(0);
    expect(lib.scans).toBe(0);
    await lib.after(1);
    expect(lib.scans).toBe(1);
  });

  it('lets a running search finish first, and searches when that found nothing', async () => {
    let finish;
    const lib = library({ flight: new Promise((r) => { finish = r; }) });
    const after = lib.after(1);
    await Promise.resolve();
    expect(lib.scans).toBe(0);
    lib.flight = null;
    finish();
    await after;
    expect(lib.scans).toBe(1);
  });

  it('is not needed when the running search found a server', async () => {
    let finish;
    const lib = library({ flight: new Promise((r) => { finish = r; }) });
    const after = lib.after(1);
    lib.flight = null;
    lib.empty = false;
    finish();
    await after;
    expect(lib.scans).toBe(0);
  });

  it('leaves a closed Library, a list with servers and a typed address alone', async () => {
    for (const over of [{ open: false }, { empty: false }, { typing: true }]) {
      const lib = library(over);
      await lib.after(1);
      expect(lib.scans, JSON.stringify(over)).toBe(0);
    }
  });

  it('is not spent on speakers that cannot be asked', async () => {
    const on = { kind: 'str', host: '192.0.2.10' };
    const others = [
      { kind: 'stock', host: '192.0.2.11' },
      { ...on, offline: true },
      { ...on, strSilent: true },
      { ...on, strNotRunning: true },
      { ...on, piSpeaker: true },
    ];
    const lib = library();
    await lib.after(runningSpeakers(others));
    await lib.after(runningSpeakers(null));
    expect(lib.scans).toBe(0);
    await lib.after(runningSpeakers([...others, on]));
    expect(lib.scans).toBe(1);
  });

  it('counts a focused address field as typing, also while it is empty', () => {
    const field = { value: '' };
    const view = { querySelectorAll: () => [field] };
    expect(typingIn(view, field)).toBe(true);
    expect(typingIn(view, {})).toBe(false);
    field.value = '192.0.2.5';
    expect(typingIn(view, {})).toBe(true);
    expect(typingIn(null, field)).toBe(false);
    expect(fileSource('views/library.js')).toContain("isTyping: () => typingIn($('view-library'), document.activeElement)");
  });

  it('is wired to the end of the speaker search, not to a timer', () => {
    expect(srcOf('discoverBoxes')).toMatch(/const list = await DiscoverBoxes\(4\);[\s\S]*libraryAfterSpeakerSearch\(runningSpeakers\(list\)\)/);
    expect(fileSource('libraryrescan.js')).not.toMatch(/setInterval|setTimeout/);
  });
});

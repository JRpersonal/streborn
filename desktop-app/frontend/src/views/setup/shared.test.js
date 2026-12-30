// The network-install card of a speaker that announces itself but answers
// nothing (discovery_silent.go serves it as offline).
import { describe, it, expect, afterEach } from 'vitest';
import { state } from '../../state.js';
import { currentHeroSilent } from './shared.js';

const BOX = { host: '192.0.2.71', kind: 'stock', name: 'Portable' };

afterEach(() => { state.boxes = []; state.setupTarget = null; });

describe('currentHeroSilent', () => {
  it('follows the live list, not the record from when the speaker was picked', () => {
    state.setupTarget = { kind: 'stock', box: { ...BOX, offline: true } };
    state.boxes = [{ ...BOX, offline: true }];
    expect(currentHeroSilent()?.host).toBe(BOX.host);
    // Its port answers: the next refresh brings the button back by itself.
    state.boxes = [{ ...BOX }];
    expect(currentHeroSilent()).toBeNull();
    // One missed refresh is no reason to take the button away.
    state.boxes = [{ ...BOX, unreachable: true }];
    expect(currentHeroSilent()).toBeNull();
  });

  it('is about a Bose original only', () => {
    state.boxes = [{ ...BOX, kind: 'str', offline: true }];
    state.setupTarget = { kind: 'str', box: state.boxes[0] };
    expect(currentHeroSilent()).toBeNull();
    state.setupTarget = { kind: 'factory-reset' };
    expect(currentHeroSilent()).toBeNull();
  });
});

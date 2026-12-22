// The app always opens with a speaker selected (speakerautopick.js): the one
// chosen last, else the first reachable one with STR; a choice made in this
// session is never overridden, and only Bose originals or no speaker at all
// leave the selection empty.
import { describe, it, expect } from 'vitest';
import { autoPickSpeaker, controllable, nextAutoPick } from './speakerautopick.js';
import { allSource, srcOf } from './test/source.js';

const BATH = { host: '192.0.2.10', port: 8888, deviceID: 'BATH', friendlyName: 'Bath', kind: 'str' };
const KITCHEN = { host: '192.0.2.11', port: 8888, deviceID: 'KITCHEN', friendlyName: 'Kitchen', kind: 'str' };
const LIVING = { host: '192.0.2.12', port: 8888, deviceID: 'LIVING', friendlyName: 'Living Room', kind: 'str' };
const BOSE = { host: '192.0.2.13', port: 8090, deviceID: 'BOSE', friendlyName: 'Attic', kind: 'stock' };
const off = (b) => ({ ...b, offline: true, offlineSinceSec: 300 });

describe('controllable', () => {
  it('is a listed speaker with STR, never a Bose original', () => {
    expect(controllable(KITCHEN)).toBe(true);
    expect(controllable(BOSE)).toBe(false);
    expect(controllable({ ...KITCHEN, host: '' })).toBe(false);
    expect(controllable(null)).toBe(false);
  });
});

describe('autoPickSpeaker', () => {
  it('picks the speaker chosen last when it is listed', () => {
    expect(autoPickSpeaker([BATH, KITCHEN, LIVING], 'LIVING')).toBe(LIVING);
  });

  it('keeps the speaker chosen last while it is offline (the list grace), no jump to another', () => {
    const away = off(LIVING);
    expect(autoPickSpeaker([BATH, KITCHEN, away], 'LIVING')).toBe(away);
  });

  it('matches by deviceID, so a new address keeps the choice', () => {
    const moved = { ...LIVING, host: '192.0.2.99' };
    expect(autoPickSpeaker([BATH, moved], 'LIVING')).toBe(moved);
  });

  it('else picks the first reachable speaker with STR in the list order', () => {
    expect(autoPickSpeaker([BATH, KITCHEN, LIVING], 'GONE')).toBe(BATH);
    expect(autoPickSpeaker([BATH, KITCHEN, LIVING], null)).toBe(BATH);
    expect(autoPickSpeaker([off(BATH), KITCHEN, LIVING], '')).toBe(KITCHEN);
    expect(autoPickSpeaker([BOSE, KITCHEN], '')).toBe(KITCHEN);
  });

  it('never picks a Bose original, even when it was the last one in a stored id', () => {
    expect(autoPickSpeaker([BOSE], 'BOSE')).toBeNull();
    expect(autoPickSpeaker([BOSE, LIVING], 'BOSE')).toBe(LIVING);
  });

  it('on the start\'s cache (no reachability yet) picks only the speaker chosen last', () => {
    expect(autoPickSpeaker([BATH, LIVING], 'LIVING', { live: false })).toBe(LIVING);
    expect(autoPickSpeaker([BATH, LIVING], 'GONE', { live: false })).toBeNull();
    expect(nextAutoPick({ boxes: [BATH, LIVING], lastID: '', live: false })).toBeNull();
  });

  it('picks none for an empty list, Bose originals only, or no speaker with STR that answers', () => {
    expect(autoPickSpeaker([], 'LIVING')).toBeNull();
    expect(autoPickSpeaker(null, '')).toBeNull();
    expect(autoPickSpeaker([BOSE], '')).toBeNull();
    expect(autoPickSpeaker([off(BATH), off(KITCHEN)], '')).toBeNull();
  });
});

describe('nextAutoPick', () => {
  const boxes = [BATH, KITCHEN, LIVING];

  it('selects when nothing is selected: the one chosen last, else the first reachable', () => {
    expect(nextAutoPick({ boxes, lastID: 'KITCHEN' })).toBe(KITCHEN);
    expect(nextAutoPick({ boxes, lastID: 'GONE' })).toBe(BATH);
    expect(nextAutoPick({ boxes: [], lastID: 'KITCHEN' })).toBeNull();
  });

  it('never overrides a choice made in this session', () => {
    expect(nextAutoPick({ current: BATH, userChose: true, boxes, lastID: 'LIVING' })).toBeNull();
    // Even one that started as a pick for you and was then chosen by hand.
    expect(nextAutoPick({ current: BATH, autoID: 'BATH', userChose: true, boxes, lastID: 'LIVING' })).toBeNull();
  });

  it('a pick for you gives way to the speaker chosen last once it turns up reachable', () => {
    expect(nextAutoPick({ current: BATH, autoID: 'BATH', boxes: [BATH], lastID: 'LIVING' })).toBeNull();
    expect(nextAutoPick({ current: BATH, autoID: 'BATH', boxes: [BATH, off(LIVING)], lastID: 'LIVING' })).toBeNull();
    expect(nextAutoPick({ current: BATH, autoID: 'BATH', boxes, lastID: 'LIVING' })).toBe(LIVING);
  });

  it('leaves a selection alone that was not a pick for you', () => {
    // The speaker chosen last itself, and one a flow selected directly (setup).
    expect(nextAutoPick({ current: LIVING, autoID: '', boxes, lastID: 'LIVING' })).toBeNull();
    expect(nextAutoPick({ current: KITCHEN, autoID: 'BATH', boxes, lastID: 'LIVING' })).toBeNull();
    expect(nextAutoPick({ current: BATH, autoID: '', boxes, lastID: 'LIVING' })).toBeNull();
  });

  it('picks again when the selected speaker left the list, even after a choice by hand', () => {
    expect(nextAutoPick({ current: null, userChose: true, boxes: [BATH, KITCHEN], lastID: 'LIVING' })).toBe(BATH);
  });
});

describe('where the rule runs', () => {
  it('after every list change in both shells, and at the cached start', () => {
    expect(srcOf('ensureSpeakerSelected')).toContain('nextAutoPick(');
    expect(srcOf('renderBoxSelect')).toContain('ensureSpeakerSelected();');
    expect(srcOf('renderBoxSelect')).not.toMatch(/strBoxes\.length === 1/);
    // A pick for you is not remembered as your choice.
    expect(srcOf('selectBox')).toMatch(/if \(opts\.auto\) \{[\s\S]*?\} else \{[\s\S]*?saveLastBox\(box\.deviceID\);/);
    expect(allSource()).toContain('const target = autoPickSpeaker(cached, lastID, { live: false });');
    expect(srcOf('applyBoxList')).toContain('state.boxesLive = true;');
  });
});

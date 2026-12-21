import { describe, it, expect, beforeEach, vi } from 'vitest';

vi.mock('./api.js', () => ({ BoxAgentVersion: vi.fn() }));

import { BoxAgentVersion } from './api.js';
import { ENGINE_STATE_TTL_MS, engineMissingFor, noteEngineState, refreshEngineState, resetEngineStateForTest } from './enginestate.js';
import { keyNoteText } from './keyoutcome.js';

const t = (k) => k;

describe('enginestate (#2694)', () => {
  beforeEach(() => { resetEngineStateForTest(); BoxAgentVersion.mockReset(); });

  it('remembers a reading for a minute, then knows nothing', () => {
    noteEngineState('h', { goLibrespot: 'missing' }, 1000);
    expect(engineMissingFor('h', 1000 + ENGINE_STATE_TTL_MS)).toBe(true);
    expect(engineMissingFor('h', 1001 + ENGINE_STATE_TTL_MS)).toBeUndefined();
    noteEngineState('h', { goLibrespot: 'present' }, 5000);
    expect(engineMissingFor('h', 5000)).toBe(false);
  });

  it('ignores a reading without an engine word', () => {
    noteEngineState('h', { version: 'v1.20.5' });
    expect(engineMissingFor('h')).toBeUndefined();
  });

  it('reads the speaker once and answers from it', async () => {
    BoxAgentVersion.mockResolvedValue({ goLibrespot: 'missing' });
    const [a, b] = await Promise.all([refreshEngineState({ host: 'h', port: 17008 }), refreshEngineState({ host: 'h', port: 17008 })]);
    expect(a).toBe(true);
    expect(b).toBe(true);
    expect(BoxAgentVersion).toHaveBeenCalledTimes(1);
  });

  it('a not-reachable press on a speaker without its engine says the engine is missing', () => {
    const note = { slot: 6, code: 'not-reachable', id: '1' };
    expect(keyNoteText(note, t, { engineMissing: true }).text).toBe('keyNote.engineMissing');
    expect(keyNoteText(note, t, { engineMissing: false }).text).toBe('keyNote.notReachable');
    expect(keyNoteText(note, t, {}).text).toBe('keyNote.notReachable');
  });
});

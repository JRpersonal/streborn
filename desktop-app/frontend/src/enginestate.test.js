import { describe, it, expect, beforeEach, vi } from 'vitest';

vi.mock('./api.js', () => ({ BoxAgentVersion: vi.fn() }));

import { BoxAgentVersion } from './api.js';
import { ENGINE_STATE_TTL_MS, engineMissingFor, noteEngineState, refreshEngineState, refuseKeyWithoutEngine, resetEngineStateForTest } from './enginestate.js';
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

describe('refuseKeyWithoutEngine (#2694)', () => {
  const old = { host: 'h', port: 17008, version: 'v1.22.2' };
  beforeEach(() => { resetEngineStateForTest(); BoxAgentVersion.mockReset(); });

  it('refuses the key of an older speaker, or one of unknown version, without its engine', async () => {
    BoxAgentVersion.mockResolvedValue({ goLibrespot: 'missing' });
    await expect(refuseKeyWithoutEngine(old)).rejects.toThrow('spotify-engine-missing');
    await expect(refuseKeyWithoutEngine({ host: 'h' })).rejects.toThrow('spotify-engine-missing');
  });

  it('lets it through when the engine is there, or the speaker does not say', async () => {
    BoxAgentVersion.mockResolvedValue({ goLibrespot: 'present' });
    await refuseKeyWithoutEngine(old);
    resetEngineStateForTest();
    BoxAgentVersion.mockRejectedValue(new Error('timeout'));
    await refuseKeyWithoutEngine(old);
  });

  it('asks nothing of a speaker that says it itself', async () => {
    await refuseKeyWithoutEngine({ ...old, version: 'v1.22.3' });
    await refuseKeyWithoutEngine({ ...old, version: 'v1.25.0' });
    expect(BoxAgentVersion).not.toHaveBeenCalled();
  });

  it('waits for the answer only so long, then goes by the last reading', async () => {
    BoxAgentVersion.mockReturnValue(new Promise(() => {}));
    await refuseKeyWithoutEngine(old, 5);
    noteEngineState('h', { goLibrespot: 'missing' });
    await expect(refuseKeyWithoutEngine(old, 5)).rejects.toThrow('spotify-engine-missing');
  });
});

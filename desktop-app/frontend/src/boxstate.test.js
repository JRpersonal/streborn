import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { allSource, fileSource, srcOf } from './test/source.js';
import { answersWithoutSTR, boxIsPi, displayTrackState, displayTrackOnPanel, displayTrackOffered, displayMessagesState, displaySplashState, displayNoticesState, folderKeysFromTopState, batteryState, identifyOutcome, arcadeState } from './boxstate.js';

describe('answersWithoutSTR', () => {
  it('is false for a missing or offline record: nothing answers, that is the dead case', () => {
    expect(answersWithoutSTR(null)).toBe(false);
    expect(answersWithoutSTR(undefined)).toBe(false);
    expect(answersWithoutSTR({ kind: 'stock', offline: true })).toBe(false);
    expect(answersWithoutSTR({ kind: 'str', strSilent: true, offline: true })).toBe(false);
  });

  it('is false for a live STR record whose agent answered', () => {
    expect(answersWithoutSTR({ kind: 'str', version: '0.9.74' })).toBe(false);
  });

  it('is true when the Bose firmware answered but the agent did not', () => {
    // This refresh only: stock :8090 answered, agent port silent.
    expect(answersWithoutSTR({ kind: 'str', version: '0.9.74', strSilent: true })).toBe(true);
    // Discovery already degraded the record.
    expect(answersWithoutSTR({ kind: 'stock', strNotRunning: true })).toBe(true);
    // STR was removed: a plain stock speaker.
    expect(answersWithoutSTR({ kind: 'stock' })).toBe(true);
  });
});

describe('displayTrackState', () => {
  it('passes the answer through when the speaker gave one', () => {
    expect(displayTrackState({ enabled: true, mode: 'both' })).toBe(true);
    expect(displayTrackState({ enabled: false })).toBe(false);
  });

  it('is unknown, not off, when there is no answer (#1083)', () => {
    expect(displayTrackState(null)).toBe(null);
    expect(displayTrackState(undefined)).toBe(null);
    expect(displayTrackState({})).toBe(null);
    expect(displayTrackState({ enabled: 'yes' })).toBe(null);
  });

  it('the settings view paints a failed read as unknown', () => {
    const settings = allSource();
    // The toggle is wired through wireToggleSection; its read-failure fallback
    // is the state painted when the speaker did not answer.
    const at = settings.indexOf("sectionId: 'displayTrackSection'");
    expect(at, 'the display-track toggle must still be wired').toBeGreaterThan(-1);
    const wiring = settings.slice(at, settings.indexOf('toggleDeps', at));
    expect(wiring).toContain('onGetError: { show: true, enabled: null }');
    expect(wiring).not.toContain('enabled: false }');
    expect(settings).toContain("t('settingsView.displayTrackUnknown')");
  });
});

describe('displayTrackOffered', () => {
  it('hides the setting only when the speaker says it is not supported (a Wave, #1305)', () => {
    expect(displayTrackOffered({ supported: false, enabled: false })).toBe(false);
    expect(displayTrackOffered({ supported: true, enabled: false })).toBe(true);
  });

  it('keeps the setting for older agents and failed reads', () => {
    expect(displayTrackOffered({ enabled: true })).toBe(true);
    expect(displayTrackOffered(null)).toBe(true);
    expect(displayTrackOffered(undefined)).toBe(true);
  });
});

describe('displayTrackOnPanel', () => {
  it('is true only when the speaker says it draws on its panel', () => {
    expect(displayTrackOnPanel({ enabled: true, onPanel: true })).toBe(true);
    expect(displayTrackOnPanel({ enabled: true, onPanel: false })).toBe(false);
  });

  it('keeps the dropout warning for older agents and failed reads', () => {
    expect(displayTrackOnPanel({ enabled: true })).toBe(false);
    expect(displayTrackOnPanel(null)).toBe(false);
    expect(displayTrackOnPanel({ onPanel: 'yes' })).toBe(false);
  });

  it('the settings view confirms only on the re-buffer path', () => {
    const settings = allSource();
    // The confirm hook of the display-track toggle: nothing to ask when the
    // speaker draws on its own panel, or when the press turns the setting off.
    expect(settings).toContain('if (!enabled || dtOnPanel) return true;');
    expect(settings).toContain("t('settingsView.displayTrackHelpPanel')");
  });
});

describe('displayMessagesState', () => {
  it('shows the setting only for a speaker that says it has a display', () => {
    expect(displayMessagesState({ enabled: true, hasDisplay: true }).show).toBe(true);
    expect(displayMessagesState({ enabled: true, hasDisplay: false }).show).toBe(false);
    expect(displayMessagesState({ enabled: true }).show).toBe(false);
  });
  it('keeps an unreadable switch unknown instead of off', () => {
    expect(displayMessagesState(null)).toEqual({ show: false, enabled: null, last: '' });
    expect(displayMessagesState({ hasDisplay: true }).enabled).toBe(null);
    expect(displayMessagesState({ hasDisplay: true, enabled: false }).enabled).toBe(false);
  });
  it('reports the last message text', () => {
    const r = { hasDisplay: true, enabled: true, lastShown: { kind: 'no-internet', text: 'No internet connection' } };
    expect(displayMessagesState(r).last).toBe('No internet connection');
    expect(displayMessagesState({ hasDisplay: true, enabled: true, lastShown: {} }).last).toBe('');
  });
});

describe('displaySplashState', () => {
  it('shows the setting only where the agent can draw on the panel', () => {
    expect(displaySplashState({ enabled: true, supported: true }).show).toBe(true);
    expect(displaySplashState({ enabled: true, supported: false }).show).toBe(false);
    expect(displaySplashState({ enabled: true }).show).toBe(false);
  });
  it('keeps an unreadable state unknown instead of off', () => {
    expect(displaySplashState(null)).toEqual({ show: false, enabled: null });
    expect(displaySplashState({ supported: true }).enabled).toBe(null);
    expect(displaySplashState({ supported: true, enabled: false }).enabled).toBe(false);
  });
});

describe('arcadeState', () => {
  it('stays hidden until a game was played, so the app does not give a game away', () => {
    expect(arcadeState(null).show).toBe(false);
    expect(arcadeState([]).show).toBe(false);
    expect(arcadeState([{ id: 'blockfall', title: 'BLOCKFALL', rounds: 0 }]).show).toBe(false);
  });
  it('lists the played games with their scores', () => {
    const st = arcadeState([
      { id: 'blockfall', title: 'BLOCKFALL', rounds: 2, best: 1200, last: 300, lastRows: 4, screenshot: 'data:image/png;base64,iVBORw0KGgo=' },
      { id: 'starguard', title: 'STARGUARD', rounds: 1, best: 80, last: 80, lastRows: 1 },
    ]);
    expect(st.show).toBe(true);
    expect(st.games).toEqual([
      { id: 'blockfall', title: 'Blockfall', best: 1200, last: 300, rows: 4, screenshot: 'data:image/png;base64,iVBORw0KGgo=' },
      { id: 'starguard', title: 'Starguard', best: 80, last: 80, rows: 1, screenshot: '' },
    ]);
  });
  it('drops a screenshot that is not a PNG data URL and an id that could break the markup', () => {
    expect(arcadeState([{ id: 'blockfall', rounds: 1, screenshot: 'javascript:alert(1)' }]).games[0].screenshot).toBe('');
    expect(arcadeState([{ id: 'x"><img', rounds: 1 }]).show).toBe(false);
  });
});

describe('displayNoticesState', () => {
  it('shows the setting only where the agent can draw on the panel', () => {
    expect(displayNoticesState({ enabled: true, supported: true })).toEqual({ show: true, enabled: true });
    expect(displayNoticesState({ enabled: false, supported: false }).show).toBe(false);
    expect(displayNoticesState(undefined)).toEqual({ show: false, enabled: null });
  });
});

describe('folderKeysFromTopState', () => {
  it('shows the switch only where the agent knows it, off by default', () => {
    expect(folderKeysFromTopState({ supported: true, enabled: false })).toEqual({ show: true, enabled: false });
    expect(folderKeysFromTopState({ supported: true, enabled: true })).toEqual({ show: true, enabled: true });
    // An unreadable value lights neither button rather than guessing.
    expect(folderKeysFromTopState({ supported: true })).toEqual({ show: true, enabled: null });
    expect(folderKeysFromTopState(null)).toEqual({ show: false, enabled: null });
    expect(folderKeysFromTopState({ enabled: true }).show).toBe(false);
  });
});

describe('batteryState', () => {
  it('shows the section only on a speaker with a battery', () => {
    expect(batteryState({ supported: false }).show).toBe(false);
    expect(batteryState(undefined)).toEqual({ show: false, enabled: null, percent: null, state: '' });
  });
  it('carries the charge, the state and the chime switch', () => {
    expect(batteryState({ supported: true, known: true, percent: 18, state: 'battery', warnTone: false }))
      .toEqual({ show: true, enabled: false, percent: 18, state: 'battery' });
  });
  it('has no charge while the agent has no reading', () => {
    expect(batteryState({ supported: true, known: false, warnTone: true }))
      .toEqual({ show: true, enabled: true, percent: null, state: '' });
  });
});

describe('identifyOutcome', () => {
  it('maps the agent answer to what the app says', () => {
    expect(identifyOutcome({ shown: true })).toBe('shown');
    expect(identifyOutcome({ shown: false, reason: 'no display' })).toBe('no-display');
    expect(identifyOutcome({ shown: false, reason: 'old agent' })).toBe('old-agent');
    expect(identifyOutcome({ shown: false, reason: 'busy' })).toBe('busy');
    expect(identifyOutcome({ shown: false })).toBe('failed');
    expect(identifyOutcome(null)).toBe('failed');
  });
});

describe('boxIsPi', () => {
  it('is true only for the STR Raspberry Pi speaker record', () => {
    expect(boxIsPi({ kind: 'str', piSpeaker: true, model: 'Raspberry Pi' })).toBe(true);
    // The agent answers the flag as the string "true" (discovery_probe.go).
    expect(boxIsPi({ piSpeaker: 'true' })).toBe(true);
    expect(boxIsPi({ kind: 'str', model: 'Raspberry Pi' })).toBe(false);
    expect(boxIsPi({ piSpeaker: false })).toBe(false);
    expect(boxIsPi({ piSpeaker: 'false' })).toBe(false);
    expect(boxIsPi(null)).toBe(false);
    expect(boxIsPi(undefined)).toBe(false);
  });

  it('hides the Radio key grid, its rows and the "Save to key" buttons', () => {
    const css = readFileSync(new URL('./style.css', import.meta.url), 'utf8');
    for (const sel of ['#presets', '#presetRowTabs', '#presetRow2Intro', '.preset-copy-row', '.sticker-hint', '.ui2-st-key', '.lib2-key', '.lib2-key-folder', '.lib-preset-btn', '.lib-ws-preset', '.lib-save-folder-btn', '.rc-pick', '.pandora-pick', '.pick', '#sp2Keys', '#ui2KeyEdit']) {
      expect(css, sel).toContain(sel);
    }
    expect(css).toMatch(/html\.pi-no-keys #view-box :is\([^)]*#presets/);
    expect(readFileSync(new URL('./views/music/ui2radio.css', import.meta.url), 'utf8')).toMatch(/html\.ui2\.pi-no-keys \.ui2-keys-head \{[^}]*display: none/);
  });

  it('marks the page from the controlled speaker, wherever the speaker changes', () => {
    expect(fileSource('pimode.js')).toContain("document.documentElement.classList.toggle('pi-no-keys', boxIsPi(state.currentBox))");
    expect(srcOf('selectBox')).toContain('syncPiMode();');
    expect(srcOf('applyBoxList')).toContain('syncPiMode();');
    expect(srcOf('renderPresets')).toContain('syncPiMode();');
    // The boot from the cached speaker list sets currentBox without selectBox.
    expect(allSource()).toContain('state.currentBox = target;\n    syncPiMode();');
  });

  it('offers no push update button on the already-installed setup screen', () => {
    const setup = fileSource('views/setup/install.js');
    expect(setup).toContain("import { boxIsPi } from '../../boxstate.js';");
    expect(setup.match(/if \(boxIsPi\(foundBox\)\) \{/g)?.length).toBeGreaterThanOrEqual(1);
    expect(setup).toContain("t('setup.piAlreadyInstalled', { ip: foundBox.host })");
    // The update button and its hint are only rendered in the non-Pi branch.
    const firstPi = setup.indexOf('if (boxIsPi(foundBox)) {');
    const firstUpdate = setup.indexOf("id=\"setupUpdateAgentBtn\"", firstPi);
    expect(firstUpdate).toBeGreaterThan(firstPi);
    const afterPi = setup.slice(firstPi, firstUpdate);
    expect(afterPi).not.toContain('setupUpdateAgentBtn');
  });

  it('hides the classic key sections and drops them from the UI 2.0 page', () => {
    const settings = fileSource('views/settings.js');
    expect(settings).toContain("body.classList.toggle('pi-no-keys', boxIsPi(state.settingsBox));");
    expect(settings).toMatch(/data-group="\$\{g\.key\}"/);
    const css = readFileSync(new URL('./style.css', import.meta.url), 'utf8');
    for (const sec of ['alarms', 'sleepTimer', 'folderKeysFromTop', 'syncKeys', 'keyMap', 'urlPreset', 'voice']) {
      expect(css, sec).toContain(`[data-ui2-sec="${sec}"]`);
    }
    expect(css).toContain('#settingsBody.pi-no-keys > details.settings-group[data-group="alarms"]');
    const arrange = srcOf('arrangeSpeakerSections');
    expect(arrange).toContain('const showKeys = !boxIsPi(ctx.box);');
    expect(arrange).toContain('if (sync && showKeys) {');
    expect(arrange).toContain("if (own === 'keys' && !tabs.includes('keys')) {");
    expect(srcOf('openWebhookKeyMap')).toContain('boxIsPi(box)');
  });
});

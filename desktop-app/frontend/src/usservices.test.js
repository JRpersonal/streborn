import { describe, it, expect } from 'vitest';
import {
  usServiceState, usServicesRegionIsUS, usServicesOptIn, usServiceStatusKey,
  usServiceCanDisconnect, usServiceNeedsLogin, pandoraFindMode, pandoraFindVisible, pandoraStationRows, agentErrorCode, agentErrorText,
  usDisconnectError, usConnectError, usConnectBlockedByOldSignIn,
} from './usservices.js';

// A GET /api/us-services answer in the agent's shape.
function status({ country = 'US', us = true, optIn = false, pandora = {}, iheart = {}, box = {} } = {}) {
  return {
    region: { country, source: 'str' },
    standIn: {
      us, optIn,
      services: [
        { type: 'PANDORA', mode: us ? 'us' : (optIn ? 'optin' : 'off'), ...pandora },
        { type: 'IHEART', mode: us ? 'us' : (optIn ? 'optin' : 'off'), ...iheart },
      ],
    },
    boxSources: { PANDORA: { status: 'absent' }, IHEART: { status: 'absent' }, ...box },
  };
}

describe('usServiceState', () => {
  it('is unknown without an answer', () => {
    expect(usServiceState(null, 'PANDORA').state).toBe('unknown');
  });
  it('is off outside the US without the opt-in', () => {
    expect(usServiceState(status({ country: 'DE', us: false }), 'PANDORA').state).toBe('off');
  });
  it('is unlinked when enabled and the speaker holds no account', () => {
    expect(usServiceState(status({ country: 'DE', us: false, optIn: true }), 'PANDORA').state).toBe('unlinked');
  });
  it('is linked while the speaker has the account but the source is not READY', () => {
    const st = usServiceState(status({ pandora: { registered: true, username: 'li***@example.com' },
      box: { PANDORA: { status: 'UNAVAILABLE', hasAccount: 'true' } } }), 'PANDORA');
    expect(st).toEqual({ state: 'linked', account: 'li***@example.com' });
  });
  it('is stale for an older carried-over account the speaker does not log in (#1630)', () => {
    const s = status({ pandora: { registered: false, hasCredential: false, carriedOver: 'ol***@example.com' },
      box: { PANDORA: { status: 'UNAVAILABLE', hasAccount: 'true' } } });
    expect(usServiceState(s, 'PANDORA')).toEqual({ state: 'stale', account: 'ol***@example.com' });
    expect(pandoraFindVisible(s)).toBe(false);
    const ih = status({ iheart: { carriedOver: '(no account name)' },
      box: { IHEART: { status: 'UNAVAILABLE', hasAccount: 'true' } } });
    expect(usServiceState(ih, 'IHEART')).toEqual({ state: 'stale', account: '' });
  });
  it('is stale for a carried-over account the speaker keeps without listing it (#2324)', () => {
    // The speaker kept the Bose-era iHeartRadio sign-in in Sources.xml, did
    // not list IHEART in /sources, and refused every new sign-in with
    // SOURCE_ALREADY_EXISTS. The row must offer Disconnect next to the form.
    const s = status({ iheart: { registered: false, hasCredential: false, carriedOver: 'ol***@example.com' } });
    const st = usServiceState(s, 'IHEART');
    expect(st).toEqual({ state: 'stale', account: 'ol***@example.com' });
    expect(usServiceCanDisconnect(st)).toBe(true);
    expect(usServiceNeedsLogin(st)).toBe(true);
  });
  it('stays unlinked when nothing was carried over and the speaker lists nothing', () => {
    expect(usServiceState(status({ iheart: { registered: false, hasCredential: false } }), 'IHEART').state).toBe('unlinked');
  });
  it('stays linked once the account was signed in through STR', () => {
    const s = status({ pandora: { registered: true, hasCredential: true, username: 'ne***@example.com', carriedOver: 'ol***@example.com' },
      box: { PANDORA: { status: 'UNAVAILABLE', hasAccount: 'true' } } });
    expect(usServiceState(s, 'PANDORA').state).toBe('linked');
  });
  it('is ready for a carried-over account the speaker lists READY', () => {
    const s = status({ pandora: { carriedOver: 'ol***@example.com' },
      box: { PANDORA: { status: 'READY', hasAccount: 'true' } } });
    expect(usServiceState(s, 'PANDORA').state).toBe('ready');
  });
  it('is linked when only the stand-in has the registration', () => {
    expect(usServiceState(status({ iheart: { registered: true } }), 'IHEART').state).toBe('linked');
  });
  it('is ready when the speaker lists the source READY with an account', () => {
    const st = usServiceState(status({ pandora: { carriedOver: 'li***@example.com' },
      box: { PANDORA: { status: 'READY', hasAccount: 'true' } } }), 'PANDORA');
    expect(st).toEqual({ state: 'ready', account: 'li***@example.com' });
  });
  it('does not show the placeholder for a carried-over source without a name', () => {
    const st = usServiceState(status({ pandora: { carriedOver: '(no account name)' },
      box: { PANDORA: { status: 'READY', hasAccount: 'true' } } }), 'PANDORA');
    expect(st.account).toBe('');
  });
  it('falls back to the region flags when the service list is missing', () => {
    const s = { standIn: { optIn: true }, boxSources: {} };
    expect(usServiceState(s, 'PANDORA').state).toBe('unlinked');
  });
});

describe('region and opt-in', () => {
  it('treats the US region or the stand-in flag as US', () => {
    expect(usServicesRegionIsUS(status())).toBe(true);
    expect(usServicesRegionIsUS({ region: { country: 'de' }, standIn: { us: false } })).toBe(false);
    expect(usServicesRegionIsUS({ region: {}, standIn: { us: true } })).toBe(true);
    expect(usServicesRegionIsUS(null)).toBe(false);
  });
  it('reads the opt-in', () => {
    expect(usServicesOptIn(status({ us: false, optIn: true }))).toBe(true);
    expect(usServicesOptIn(status({ us: false }))).toBe(false);
  });
});

describe('status line and actions', () => {
  it('names the account when there is one', () => {
    expect(usServiceStatusKey({ state: 'ready', account: 'x' })).toBe('usServices.stateReady');
    expect(usServiceStatusKey({ state: 'ready', account: '' })).toBe('usServices.stateReadyNoName');
    expect(usServiceStatusKey({ state: 'linked', account: 'x' })).toBe('usServices.stateLinked');
    expect(usServiceStatusKey({ state: 'linked', account: '' })).toBe('usServices.stateLinkedNoName');
    expect(usServiceStatusKey({ state: 'stale', account: 'x' })).toBe('usServices.stateStale');
    expect(usServiceStatusKey({ state: 'stale', account: '' })).toBe('usServices.stateStaleNoName');
    expect(usServiceStatusKey({ state: 'unlinked' })).toBe('usServices.stateUnlinked');
    expect(usServiceStatusKey({ state: 'off' })).toBe('usServices.stateOff');
  });
  it('offers Disconnect only for an account on the speaker', () => {
    expect(usServiceCanDisconnect({ state: 'ready' })).toBe(true);
    expect(usServiceCanDisconnect({ state: 'linked' })).toBe(true);
    expect(usServiceCanDisconnect({ state: 'unlinked' })).toBe(false);
    expect(usServiceCanDisconnect(null)).toBe(false);
    expect(usServiceCanDisconnect({ state: 'stale' })).toBe(true);
  });
  it('shows the login form unless an account is connected or being set up', () => {
    expect(usServiceNeedsLogin({ state: 'stale' })).toBe(true);
    expect(usServiceNeedsLogin({ state: 'unlinked' })).toBe(true);
    expect(usServiceNeedsLogin({ state: 'linked' })).toBe(false);
    expect(usServiceNeedsLogin({ state: 'ready' })).toBe(false);
  });
});

describe('pandoraFindVisible', () => {
  it('shows Pandora in Find only when the speaker lists it READY', () => {
    expect(pandoraFindVisible(status({ box: { PANDORA: { status: 'READY', hasAccount: 'true' } } }))).toBe(true);
    expect(pandoraFindVisible(status({ box: { PANDORA: { status: 'UNAVAILABLE', hasAccount: 'true' } } }))).toBe(false);
    expect(pandoraFindVisible(status({ country: 'DE', us: false, box: { PANDORA: { status: 'READY', hasAccount: 'true' } } }))).toBe(false);
    expect(pandoraFindVisible(null)).toBe(false);
  });
});

// #1763: an account on the speaker that lists Pandora UNAVAILABLE hid the
// entry without a word.
describe('pandoraFindMode', () => {
  it('opens the stations when READY, greys the entry when UNAVAILABLE with an account', () => {
    expect(pandoraFindMode(status({ box: { PANDORA: { status: 'READY', hasAccount: 'true' } } }))).toBe('ready');
    expect(pandoraFindMode(status({ box: { PANDORA: { status: 'UNAVAILABLE', hasAccount: 'true' } } }))).toBe('unavailable');
    expect(pandoraFindMode(status({ pandora: { registered: true }, box: { PANDORA: { status: 'UNAVAILABLE' } } }))).toBe('unavailable');
  });
  it('stays hidden without an account, with the service off, without an answer, or for a stale account', () => {
    expect(pandoraFindMode(status({ box: { PANDORA: { status: 'UNAVAILABLE' } } }))).toBe('hidden');
    expect(pandoraFindMode(status({ country: 'DE', us: false, box: { PANDORA: { status: 'UNAVAILABLE', hasAccount: 'true' } } }))).toBe('hidden');
    expect(pandoraFindMode(null)).toBe('hidden');
    expect(pandoraFindMode(status({ pandora: { carriedOver: 'ol***@example.com' },
      box: { PANDORA: { status: 'UNAVAILABLE', hasAccount: 'true' } } }))).toBe('hidden');
    // linked but the speaker reports something other than UNAVAILABLE (still logging in)
    expect(pandoraFindMode(status({ pandora: { registered: true }, box: { PANDORA: { status: 'absent' } } }))).toBe('hidden');
  });
});

describe('pandoraStationRows', () => {
  it('builds rows and drops stations without a location', () => {
    const rows = pandoraStationRows({ status: 'READY', stations: [
      { name: 'Jazz Radio', location: '111', type: 'stationurl', art: 'https://img.example.com/1.jpg' },
      { name: '', itemName: 'Blues Radio', location: ' 222 ', art: 'javascript:alert(1)' },
      { name: 'Broken', location: '' },
    ] });
    expect(rows).toEqual([
      { name: 'Jazz Radio', location: '111', type: 'stationurl', art: 'https://img.example.com/1.jpg', presetable: true },
      { name: 'Blues Radio', location: '222', type: 'stationurl', art: '', presetable: true },
    ]);
  });
  it('accepts an empty or missing list', () => {
    expect(pandoraStationRows({ stations: [] })).toEqual([]);
    expect(pandoraStationRows(null)).toEqual([]);
  });
  it('keeps a station the speaker marks as not presetable', () => {
    expect(pandoraStationRows([{ name: 'x', location: '1', presetable: false }])[0].presetable).toBe(false);
  });
});

describe('agent errors', () => {
  it('reads the code and the message', () => {
    const err = new Error('status 409: {"code":"not-linked","error":"No Pandora account is linked to this speaker."}\n');
    expect(agentErrorCode(err)).toBe('not-linked');
    expect(agentErrorText(err)).toBe('No Pandora account is linked to this speaker.');
    expect(agentErrorCode('timeout')).toBe('');
    expect(agentErrorText('timeout')).toBe('timeout');
  });
});

describe('usDisconnectError', () => {
  it('names a speaker that kept the account, and passes other reasons on (#1101)', () => {
    const still = new Error('status 502: {"code":"still-linked","error":"the speaker still lists the account after the removal"}');
    expect(usDisconnectError(still)).toEqual(['usServices.disconnectStillLinked', {}]);
    const refused = new Error('status 502: {"code":"remove-refused","error":"the speaker refused to remove the account: status 500"}');
    expect(usDisconnectError(refused)).toEqual(['usServices.disconnectFailed', { err: 'the speaker refused to remove the account: status 500' }]);
    expect(usDisconnectError('timeout')).toEqual(['usServices.disconnectFailed', { err: 'timeout' }]);
  });
});

describe('usConnectError', () => {
  it('turns the firmware iHeart profileId limit into its own sentence', () => {
    const tooLarge = new Error('status 502: {"code":"iheart-profileid-too-large","error":"The speaker\'s built-in iHeartRadio client cannot handle newer iHeart accounts"}');
    expect(usConnectError(tooLarge)).toEqual(['usServices.iheartProfileTooLarge', {}]);
  });
  it('names an older sign-in that blocks the new one, from an older or a newer agent (#2324)', () => {
    const older = new Error('status 502: {"code":"account-refused","error":"the speaker refused the account (speaker error 1024 SOURCE_ALREADY_EXISTS)"}\n');
    expect(usConnectError(older)).toEqual(['usServices.connectAccountExists', {}]);
    expect(usConnectBlockedByOldSignIn(older)).toBe(true);
    const newer = new Error('status 502: {"code":"account-exists","error":"the speaker still holds an older sign-in for this account (speaker error 1024 SOURCE_ALREADY_EXISTS)"}');
    expect(usConnectError(newer)).toEqual(['usServices.connectAccountExists', {}]);
    expect(usConnectBlockedByOldSignIn(newer)).toBe(true);
    const wrongPassword = new Error('status 502: {"code":"account-refused","error":"the speaker refused the account (speaker error 1003 MUSIC_SERVICE_LOGIN_FAILED)"}');
    expect(usConnectBlockedByOldSignIn(wrongPassword)).toBe(false);
    expect(usConnectBlockedByOldSignIn('timeout')).toBe(false);
  });
  it('says the firmware blocks the account and offers no removal when nothing is left to remove (#2324)', () => {
    const blocked = new Error('status 502: {"code":"account-blocked","error":"The speaker keeps refusing this account although no older sign-in is left that STR can remove. The block sits inside the speaker\'s firmware."}');
    expect(usConnectError(blocked)).toEqual(['usServices.connectAccountBlocked', {}]);
    expect(usConnectBlockedByOldSignIn(blocked)).toBe(false);
    // Even when the text names the firmware error, the code decides.
    const blockedNamed = new Error('status 502: {"code":"account-blocked","error":"speaker error 1024 SOURCE_ALREADY_EXISTS"}');
    expect(usConnectBlockedByOldSignIn(blockedNamed)).toBe(false);
  });
  it('passes any other refusal on with the agent reason', () => {
    const refused = new Error('status 502: the speaker refused the account: status 500');
    expect(usConnectError(refused)).toEqual(['usServices.connectFailed', { err: 'status 502: the speaker refused the account: status 500' }]);
    expect(usConnectError('timeout')).toEqual(['usServices.connectFailed', { err: 'timeout' }]);
  });
});

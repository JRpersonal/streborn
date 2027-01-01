// Saving a Spotify playlist to a hardware key reported success while the
// speaker already knew the key would be refused when pressed (#976). Both
// recall paths gate on the same question; only the SAVE side had no gate.
//
// The first half shipped in v0.9.86 and asked the LOGIN question, which is what
// CanRecall answers. The half #976 actually asked for is the ENTITLEMENT: a free
// Spotify account cannot do the on-demand playback a recall needs, so a key saved
// on one stores fine and then never plays, and nothing at save time said so.
//
// The reporter also read the login warning as a claim about his account while he
// was streaming Spotify at that moment. He was: to the speaker's own Bose
// receiver, not to STR's "(STR)" entry, which is the thing that had not been
// picked. The sentence now says which one it means.
//
// Since #2434 the agent refuses such a key before storing it, and the notices
// after a save judge the KEY (its account, the speaker's fallback), not the
// account logged in now: "needs Premium" showed for a key another household
// account plays (keySaveNotice, spotifykeyblock.js).
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'fs';
import { fileURLToPath } from 'url';
import { dirname, join } from 'path';
import { allSource, srcOf } from './test/source.js';
import { KEY_SAVE_NOTICE_TEXT, blockInfoFromReply, keySaveNotice } from './spotifykeyblock.js';

const here = dirname(fileURLToPath(import.meta.url));
const main = allSource();
const bundleDir = join(here, 'i18n', 'bundles');
const langs = ['ar', 'de', 'en', 'es', 'fr', 'ja', 'lt', 'lv', 'nl', 'pl', 'cs', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];
const KEY = 'preset.spotifyKeyNeedsLogin';
const PREMIUM = 'preset.spotifyKeyNeedsPremium';
const PLAN = 'preset.spotifyKeyPlanUnknown';
const NO_LOGIN = 'preset.spotifyKeyNoLogin';
const NO_PLAY = 'preset.spotifyKeyNoPlayableAccount';

const save = srcOf('saveSpotifyToSlot');
const bundle = (lang) => JSON.parse(readFileSync(join(bundleDir, `${lang}.json`), 'utf8'));

// One app run: the once-per-run flag lives as long as the returned function,
// the way the module-level flag in save.js lives as long as the app. extra
// carries the rest of what the save read (gate, info, account, uri).
function appRun() {
  let planHintShown = false;
  return (canRecall, premiumRequired, planKnown, extra = {}) => {
    const notice = keySaveNotice({ canRecall, premiumRequired, planKnown, planHintShown, ...extra });
    if (notice === 'plan-unknown') planHintShown = true;
    return notice === 'none' ? null : KEY_SAVE_NOTICE_TEXT[notice];
  };
}

function decide(canRecall, premiumRequired, planKnown, extra) {
  return appRun()(canRecall, premiumRequired, planKnown, extra);
}

// A /spotify/info reply as the save reads it: logged in as active, the
// blocked accounts as the speaker lists them.
const reply = (active, blocked = []) => blockInfoFromReply({ account: active, canRecall: true, blockedAccounts: blocked });

describe('saving a Spotify key that cannot play', () => {
  it('warns when the speaker says it cannot recall', () => {
    expect(decide(false, false)).toBe(KEY);
  });

  it('warns about a free account, which is what #976 asked for', () => {
    // The speaker is picked and streaming; the plan is what will refuse the key.
    expect(decide(true, true)).toBe(PREMIUM);
    expect(decide(true, true, true, { account: 'me', info: reply('me') })).toBe(PREMIUM);
  });

  it('stays quiet when the speaker can recall', () => {
    expect(decide(true, false)).toBeNull();
  });

  it('hints softly when the speaker could not read the plan (#1314)', () => {
    // premiumRequired false with no plan is Premium OR an unanswered question
    // (Spotify answering 429). A free account would make the key silent, so
    // the save says the plan went unchecked and what the key needs.
    expect(decide(true, false, false)).toBe(PLAN);
    expect(decide(true, false, true)).toBeNull();
    // The login notice and the free-account notice still win.
    expect(decide(false, false, false)).toBe(KEY);
    expect(decide(true, true, false)).toBe(PREMIUM);
    // An unreadable speaker stays silent, as every other gate does.
    expect(decide(true, false, undefined)).toBeNull();
    expect(decide(undefined, undefined, undefined)).toBeNull();
  });

  it('gives the plan hint once per app run, not on every save', () => {
    // A Premium account whose token cannot read the plan stays "unknown" for
    // good; repeating the hint on every save would nag exactly those users.
    const run = appRun();
    expect(run(true, false, false)).toBe(PLAN);
    expect(run(true, false, false)).toBeNull();
    expect(run(true, false, false)).toBeNull();
    // The real warnings are not rationed.
    expect(run(false, false, false)).toBe(KEY);
    expect(run(true, true, false)).toBe(PREMIUM);
    expect(run(true, true, false)).toBe(PREMIUM);
    // A new run shows it again.
    expect(appRun()(true, false, false)).toBe(PLAN);
  });

  it('keeps the once-per-run flag outside the save function', () => {
    // Declared inside saveSpotifyToSlot it would reset on every save.
    expect(main).toContain('let spotifyPlanHintShown = false;');
    expect(save).not.toContain('let spotifyPlanHintShown');
    expect(save).toContain('planHintShown: spotifyPlanHintShown');
  });

  it('stays quiet when the speaker is too old to say', () => {
    // An agent that predates the fields sends nothing. "Cannot tell" must never
    // become a warning, or every un-updated speaker would cry wolf.
    expect(decide(undefined, undefined)).toBeNull();
    expect(decide(true, undefined)).toBeNull();
  });

  it('reads every answer from the fetch it already makes', () => {
    // No extra request: SpotifyNowPlaying is read on this path anyway.
    expect(save).toContain('np.canRecall');
    expect(save).toContain('np.premiumRequired');
    expect(save).toContain('np.keySaveGate === true');
    expect(save).toContain('blockInfoFromReply(np)');
  });

  it('warns AFTER saving, and does not refuse the save', () => {
    // The key becomes good the moment the speaker is picked in Spotify once,
    // so refusing to store it would throw away work the user will want. The
    // refusing is the agent's (#2434), not the app's.
    const saved = save.indexOf('report.saved(');
    const warned = save.indexOf('keySaveNotice(');
    expect(saved).toBeGreaterThan(-1);
    expect(warned).toBeGreaterThan(saved);
    expect(save.slice(saved, warned)).not.toMatch(/\breturn\b/);
  });

  it('asks for the plan once more before saying it could not be checked (#1339)', () => {
    // A different account had just picked the speaker; its plan arrived 47 ms
    // before the save and the hint was shown anyway. The re-read sits between
    // the save and the gate, only runs when the plan was missing, and only
    // the hint depends on it.
    const saved = save.indexOf('report.saved(');
    const reread = save.indexOf('if (planKnown === false)');
    const gated = save.indexOf('keySaveNotice(');
    expect(reread).toBeGreaterThan(saved);
    expect(gated).toBeGreaterThan(reread);
    const block = save.slice(reread, gated);
    expect(block).toContain('SpotifyNowPlaying(box.host, box.port)');
    expect(block).toContain('planKnown = !!again.product');
    expect(block).not.toMatch(/\breturn\b/);
  });
});

describe('the notice after a save judges the key, not the account logged in now (#2434)', () => {
  it('trusts an agent that judged the key before storing it', () => {
    // Such an agent refuses a key no account could play (422), so a key it
    // stored plays: the app's own guesses would only contradict it.
    const gate = { gate: true, account: 'free1', info: reply('free1', [{ account: 'free1', kind: 'refused', free: true }]) };
    expect(decide(true, true, true, gate)).toBeNull();
    expect(decide(false, false, true, gate)).toBeNull();
    // The one thing it lets through is a plan it could not read.
    expect(decide(true, false, false, gate)).toBe(PLAN);
  });

  it('stays quiet for a free account whose key another household account plays', () => {
    // The reporter's speaker after #2434: the engine sits on a free account,
    // and the speaker lists it with keysPlay (its fallback plays the key with
    // a Premium account). premiumRequired is about the logged-in account only.
    const info = reply('free1', [{ account: 'free1', kind: 'refused', free: true, keysPlay: true }]);
    expect(decide(true, true, true, { account: 'free1', uri: 'spotify:playlist:x', info })).toBeNull();
  });

  it('stays quiet when the key belongs to another account than the one logged in', () => {
    // A recall switches to the key's own account; the logged-in plan says
    // nothing about it.
    expect(decide(true, true, true, { account: 'premium1', info: reply('free1') })).toBeNull();
  });

  it('says what the badge says for a key nobody will play', () => {
    // An older agent stored the key. Refused, nothing to fall back to: the
    // same words the agent's refusal uses, not "needs Premium".
    const refused = reply('acct', [{ account: 'acct', kind: 'refused', free: true }]);
    expect(decide(true, true, true, { account: 'acct', info: refused })).toBe(NO_PLAY);
    const blocked = reply('acct', [{ account: 'acct', kind: 'refused' }]);
    expect(decide(true, false, true, { account: 'acct', info: blocked })).toBe(NO_PLAY);
    // Liked Songs never plays under another account, fallback or not.
    const fallback = reply('acct', [{ account: 'acct', kind: 'refused', keysPlay: true }]);
    expect(decide(true, false, true, { account: 'acct', uri: 'spotify:user:acct:collection', info: fallback })).toBe(NO_PLAY);
    // A rejected login, and a key saved with no account under a blocked one.
    const rejected = reply('acct', [{ account: 'acct', kind: 'loginRejected' }]);
    expect(decide(true, false, true, { account: 'acct', info: rejected })).toBe(NO_LOGIN);
    expect(decide(true, false, true, { account: '', info: blocked })).toBe(NO_LOGIN);
  });

  it('every notice has its words in every language', () => {
    for (const k of Object.values(KEY_SAVE_NOTICE_TEXT)) {
      for (const lang of langs) expect(bundle(lang)[k], `${lang} ${k}`).toBeTruthy();
    }
  });
});

describe('the wording claims only what STR can see', () => {
  it('names the (STR) entry instead of claiming there is no Spotify login', () => {
    const en = bundle('en');
    expect(en[KEY]).toContain('(STR)');
    expect(en[KEY]).not.toMatch(/no Spotify login/i);
    // The free-account limitation belongs in the same sentence the speaker's own
    // refusal (recallgate.go) and the phone remote already put it in.
    expect(en[KEY]).toMatch(/free/i);
  });

  it('has both warnings in every language', () => {
    for (const lang of langs) {
      const b = bundle(lang);
      expect(b[KEY], `${lang} is missing ${KEY}`).toBeTruthy();
      expect(b[PREMIUM], `${lang} is missing ${PREMIUM}`).toBeTruthy();
      expect(b[KEY], `${lang} does not name the (STR) entry`).toContain('(STR)');
      expect(b[PREMIUM], `${lang} does not name Premium`).toMatch(/Premium/);
      expect(b[PLAN], `${lang} is missing ${PLAN}`).toBeTruthy();
      expect(b[PLAN], `${lang} does not name Premium`).toMatch(/Premium/);
    }
  });

  it('keeps real umlauts in the German warnings', () => {
    for (const k of [KEY, PREMIUM]) {
      const de = bundle('de')[k];
      expect(de).toMatch(/[äöüß]/);
      expect(de).not.toMatch(/\b(oeffne|waehl|Lautsprecheranmeldung)\b/);
    }
  });
});

describe('the save leaves a trace', () => {
  it('records what the gate decided and what it decided it from', () => {
    // "I saw two different notices for one long press" was unanswerable from a
    // diagnostic bundle: the app logged nothing for a save at all.
    expect(main).toContain('LogSpotifySaveGate(box.host, slot,');
    expect(main).toContain("canRecall === undefined ? 'unknown' :");
    expect(main).toContain("premiumRequired === undefined ? 'unknown' :");
    expect(save).toContain("(gate ? ' (agent judged the key)' : '')");
  });
});

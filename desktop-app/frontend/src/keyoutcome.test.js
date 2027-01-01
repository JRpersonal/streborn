// What became of a Spotify key press that went on in the background
// (keyoutcome.js, #2318): the agent's notes in /api/status become words close
// to the key, an unknown code is never shown, and a note is shown once.
import { describe, it, expect, beforeEach } from 'vitest';
import { setLocale, t } from './i18n/index.js';
import {
  KEY_NOTE_MAX_AGE_SEC,
  dismissKeyNote,
  keyNoteSeenKey,
  keyNoteForPress,
  keyNoteText,
  keyNotesFromStatus,
  keyNotesToShow,
  markKeyNotesShown,
  seenAfterRestart,
  refusedKeyOwnWords,
} from './keyoutcome.js';
import de from './i18n/bundles/de.json';
import en from './i18n/bundles/en.json';

const BUNDLES = import.meta.glob('./i18n/bundles/*.json', { eager: true, import: 'default' });
const KEYS = ['keyNote.noLogin', 'keyNote.notReachable', 'keyNote.engineMissing', 'keyNote.accountRefusedNamed', 'keyNote.accountRefused', 'keyNote.dismiss',
  'keyNote.accountBusyNamed', 'keyNote.accountBusy', 'keyNote.accountBusyContinuedNamed', 'keyNote.accountBusyContinued',
  'keyNote.keyAccountNoLoginNamed', 'keyNote.keyAccountNoLogin', 'keyNote.keyLoginMissingNamed', 'keyNote.keyLoginMissing',
  'keyNote.keyFreeTitle', 'keyNote.keyAccountFree', 'keyNote.keyFreeFixLabel', 'keyNote.keyFreeFix'];

const note = (slot, code, extra = '') => `<strKeyNote slot="${slot}" code="${code}" id="17650${slot}" ageSec="14"${extra}/>`;
const status = (...notes) => `<nowPlaying deviceID="device-id-here" source="UPNP"><playStatus>STOP_STATE</playStatus>${notes.join('')}</nowPlaying>`;

beforeEach(() => setLocale('en'));

describe('keyNotesFromStatus', () => {
  it('reads every known note, by key, with the account name decoded', () => {
    const xml = status(
      note(12, 'account-refused-played-current', ' account="Grace &#34;G&#34; &amp; co"'),
      note(3, 'no-login'),
      note(4, 'not-reachable'),
      note(5, 'spotify-refused'),
    );
    const got = keyNotesFromStatus(xml);
    expect(got.map((n) => [n.slot, n.code])).toEqual([
      [3, 'no-login'], [4, 'not-reachable'], [5, 'spotify-refused'], [12, 'account-refused-played-current'],
    ]);
    expect(got[3].account).toBe('Grace "G" & co');
    expect(got[0].account).toBe('');
  });

  it('shows nothing for no note, an unknown code, a bad key or a note past its window', () => {
    expect(keyNotesFromStatus(status())).toEqual([]);
    expect(keyNotesFromStatus(null)).toEqual([]);
    expect(keyNotesFromStatus(status(note(2, 'some-future-code')))).toEqual([]);
    expect(keyNotesFromStatus(status(note(2, 'toString')))).toEqual([]);
    expect(keyNotesFromStatus(status(note(13, 'no-login')))).toEqual([]);
    expect(keyNotesFromStatus(status('<strKeyNote slot="2" code="no-login" id="1" ageSec="121"/>'))).toEqual([]);
    expect(keyNotesFromStatus(status('<strKeyNote slot="2" code="no-login" id="1" ageSec="120"/>'))).toHaveLength(1);
    expect(keyNotesFromStatus(status('<strKeyNote slot="2" code="no-login" ageSec="3"/>'))).toEqual([]);
    expect(KEY_NOTE_MAX_AGE_SEC).toBe(120);
  });
});

describe('the busy-account notes', () => {
  it('reads both names and says who played', () => {
    const [n] = keyNotesFromStatus(status(note(7, 'account-busy-played-other', ' account="Alex" playsAs="Sam &amp; Kim"')));
    expect(n.playsAs).toBe('Sam & Kim');
    expect(keyNoteText(n, t).text).toBe('Played with Sam & Kim because Alex is listening elsewhere.');
  });

  it('says the speaker went on with another account', () => {
    const [n] = keyNotesFromStatus(status(note(2, 'account-busy-continued-other', ' account="Alex" playsAs="Sam"')));
    expect(keyNoteText(n, t).text).toBe('Alex started listening elsewhere, so this speaker went on with Sam.');
  });

  it('names nobody when a name is missing', () => {
    const [n] = keyNotesFromStatus(status(note(7, 'account-busy-played-other', ' account="Alex"')));
    expect(keyNoteText(n, t).text).toBe(en['keyNote.accountBusy']);
    const [c] = keyNotesFromStatus(status(note(7, 'account-busy-continued-other')));
    expect(keyNoteText(c, t).text).toBe(en['keyNote.accountBusyContinued']);
  });

  it('is no failed press', () => {
    const xml = status(note(7, 'account-busy-played-other', ' account="Alex" playsAs="Sam"'));
    expect(keyNoteForPress(xml, 7, Date.now() - 1000, Date.now())).toBeNull();
  });
});

describe('a Liked Songs key whose account has no login here', () => {
  it('names the account and says how to bring its login back, or says it unnamed', () => {
    const [n] = keyNotesFromStatus(status(note(11, 'key-account-no-login', ' account="Grace"')));
    expect(keyNoteText(n, t).text).toBe("This key holds Grace's own Spotify list, and Grace's login is not on this speaker, so it did not play. "
      + "Grace can pick this speaker's entry ending in (STR) once in the Spotify app.");
    const [anon] = keyNotesFromStatus(status(note(11, 'key-account-no-login')));
    expect(keyNoteText(anon, t).text).toBe(en['keyNote.keyAccountNoLogin']);
  });

  it('is a failed press', () => {
    const xml = status(note(11, 'key-account-no-login', ' account="Grace"'));
    const at = Date.now();
    expect(keyNoteForPress(xml, 11, at - 20000, at)).toMatchObject({ slot: 11, code: 'key-account-no-login' });
  });
});

// Discussion #1077 (ST10, v1.20.3): key 5 was saved under an account whose
// login Spotify had ended; the account logged in could not open its playlist
// and nothing played, without a word. The agent now notes it on the key.
describe('a key whose account has no login here and whose list the logged-in account cannot open', () => {
  it('names the account and the one tap that brings it back, or says it unnamed', () => {
    const [n] = keyNotesFromStatus(status(note(5, 'key-login-missing', ' account="Grace"')));
    expect(keyNoteText(n, t).text).toBe("This key did not play: Grace is not signed in on this speaker, and the account that is cannot open this list. "
      + "Grace can open the Spotify app and tap this speaker's entry ending in (STR) once.");
    const [anon] = keyNotesFromStatus(status(note(5, 'key-login-missing')));
    expect(keyNoteText(anon, t).text).toBe(en['keyNote.keyLoginMissing']);
  });

  it('is a failed press', () => {
    const xml = status(note(5, 'key-login-missing', ' account="Grace"'));
    const at = Date.now();
    expect(keyNoteForPress(xml, 5, at - 20000, at)).toMatchObject({ slot: 5, code: 'key-login-missing' });
  });

  it('says it in every language with the account twice and the (STR) entry, in German with du', () => {
    for (const [file, b] of Object.entries(BUNDLES)) {
      expect(b['keyNote.keyLoginMissingNamed'].match(/\{\{account\}\}/g), file).toHaveLength(2);
      expect(b['keyNote.keyLoginMissingNamed'], file).toContain('(STR)');
      expect(b['keyNote.keyLoginMissing'], file).toContain('(STR)');
    }
    expect(de['keyNote.keyLoginMissing']).toContain('Öffne die Spotify-App');
  });
});

describe('keyNoteText', () => {
  it('names the key and says why and what to do', () => {
    const [n] = keyNotesFromStatus(status(note(12, 'account-refused-played-current', ' account="Grace"')));
    expect(keyNoteText(n, t)).toEqual({
      key: 'Key 12 (6 ×2)',
      text: "Spotify refused Grace's login on this speaker, so the key played with the speaker's current account instead. "
        + "Grace can pick the speaker's entry ending in (STR) in the Spotify app to bring their account back.",
    });
    const [anon] = keyNotesFromStatus(status(note(2, 'account-refused-played-current')));
    expect(keyNoteText(anon, t).text).toContain("another account's login");
    const [nl] = keyNotesFromStatus(status(note(1, 'no-login')));
    expect(keyNoteText(nl, t)).toEqual({ key: 'Key 1', text: en['keyNote.noLogin'] });
    const [nr] = keyNotesFromStatus(status(note(1, 'not-reachable')));
    expect(keyNoteText(nr, t).text).toBe('Spotify was not reachable, so the key did not play. Press it again in a moment.');
  });

  // #2694: a speaker whose Spotify engine an interrupted update left behind
  // says so, and names the run that brings it back, instead of "press again".
  it('the missing engine names the update that brings it back', () => {
    const [n] = keyNotesFromStatus(status(note(3, 'engine-missing')));
    expect(keyNoteText(n, t)).toEqual({
      key: 'Key 3',
      text: "This speaker's Spotify engine is missing, so Spotify keys can't play. "
        + 'Run the speaker update again (Update all speakers) and it comes back.',
    });
    setLocale('de');
    expect(keyNoteText(n, t).text).toBe('Auf diesem Lautsprecher fehlt die Spotify-Engine, deshalb können Spotify-Tasten '
      + 'nicht spielen. Starte das Lautsprecher-Update noch einmal (Alle Lautsprecher aktualisieren), dann ist sie wieder da.');
    // Every language names its own label of the button.
    for (const [file, b] of Object.entries(BUNDLES)) {
      expect(b['keyNote.engineMissing'], file).toContain(b['updateAll.title']);
    }
  });

  it('the refused audio key reuses the refusal notice\'s words', () => {
    const [n] = keyNotesFromStatus(status(note(5, 'spotify-refused')));
    expect(keyNoteText(n, t).text).toBe(en['spotify.accountRefused']);
  });

  it('names the speaker\'s entries when it knows the speaker (#2464)', () => {
    const [n] = keyNotesFromStatus(status(note(6, 'spotify-refused')));
    expect(keyNoteText(n, t, { speaker: 'Bose (Grace right)' }).text)
      .toBe("Spotify won't stream this account on “Bose (Grace right) (STR)”. If the Spotify app also lists “Bose (Grace right)” without (STR), that one still plays it.");
  });

  it('a code it does not know has no words', () => {
    expect(keyNoteText({ slot: 1, code: 'some-future-code' }, t)).toBeNull();
    expect(keyNoteText(null, t)).toBeNull();
  });
});

describe('keyNoteSpeaker (#2464)', () => {
  it('is the name the engine advertises, else the speaker\'s own', async () => {
    const { keyNoteSpeaker } = await import('./views/music/keynote.js');
    const box = { host: '192.0.2.40', name: 'Grace right' };
    expect(keyNoteSpeaker(box, { spotifyRefusal: { host: '192.0.2.40', speaker: 'Bose (Grace right)' } })).toBe('Bose (Grace right)');
    expect(keyNoteSpeaker(box, { spotifyRefusal: { host: '192.0.2.41', speaker: 'Office' } })).toBe('Grace right');
    expect(keyNoteSpeaker(box, { spotifyRefusal: null })).toBe('Grace right');
    expect(keyNoteSpeaker(null, {})).toBe('');
  });

  it('is the speaker\'s friendly name, not the agent name "str-<ip>" (#2534)', async () => {
    const { keyNoteSpeaker } = await import('./views/music/keynote.js');
    const box = { host: '192.0.2.239', name: 'str-192.0.2.239', friendlyName: 'Bose (Grace left)' };
    expect(keyNoteSpeaker(box, { spotifyRefusal: null })).toBe('Bose (Grace left)');
    expect(keyNoteText({ slot: 1, code: 'spotify-refused', id: '1' }, t, { speaker: keyNoteSpeaker(box, {}) }).text)
      .toBe("Spotify won't stream this account on “Bose (Grace left) (STR)”. If the Spotify app also lists “Bose (Grace left)” without (STR), that one still plays it.");
    // No friendly name known yet: the agent name is still better than nothing.
    expect(keyNoteSpeaker({ host: '192.0.2.239', name: 'str-192.0.2.239' }, {})).toBe('str-192.0.2.239');
  });
});

describe('keyNoteForPress (#2464)', () => {
  const at = 1_765_000_000_000;
  const aged = (slot, code, ageSec) => `<strKeyNote slot="${slot}" code="${code}" id="9${slot}${ageSec}" ageSec="${ageSec}"/>`;

  it('finds the note of this press that says it did not play', () => {
    const xml = status(aged(6, 'spotify-refused', 1));
    expect(keyNoteForPress(xml, 6, at, at + 3000)).toMatchObject({ slot: 6, code: 'spotify-refused' });
    expect(keyNoteForPress(status(aged(6, 'no-login', 2)), 6, at, at + 2000)).toMatchObject({ code: 'no-login' });
    expect(keyNoteForPress(status(aged(6, 'not-reachable', 2)), 6, at, at + 2000)).toMatchObject({ code: 'not-reachable' });
    expect(keyNoteForPress(status(aged(6, 'engine-missing', 2)), 6, at, at + 2000)).toMatchObject({ code: 'engine-missing' });
  });

  it('never a note about another key, an older press, or a press that played', () => {
    expect(keyNoteForPress(status(aged(5, 'spotify-refused', 1)), 6, at, at + 3000)).toBeNull();
    // Pressed a minute earlier: the card's play is not what it is about.
    expect(keyNoteForPress(status(aged(6, 'spotify-refused', 60)), 6, at, at + 3000)).toBeNull();
    // The key played, with the speaker's current account.
    expect(keyNoteForPress(status(aged(6, 'account-refused-played-current', 1)), 6, at, at + 3000)).toBeNull();
    expect(keyNoteForPress(status(), 6, at, at + 3000)).toBeNull();
    expect(keyNoteForPress('', 6, at, at + 3000)).toBeNull();
    expect(keyNoteForPress(status(aged(6, 'spotify-refused', 1)), 0, at, at + 3000)).toBeNull();
  });
});

describe('shown once', () => {
  const host = '192.0.2.40';
  const xml = status(note(3, 'no-login'));

  it('a note stays while it is fresh and on screen, and never comes back once it left', () => {
    const notes = keyNotesFromStatus(xml);
    let seen = {};
    let shown = keyNotesToShow(notes, seen, host);
    expect(shown).toHaveLength(1);
    seen = markKeyNotesShown(seen, shown, host);
    expect(seen[keyNoteSeenKey(host, notes[0])]).toBe('showing');
    // The next poll still carries it: it stays.
    shown = keyNotesToShow(keyNotesFromStatus(xml), seen, host);
    expect(shown).toHaveLength(1);
    seen = markKeyNotesShown(seen, shown, host);
    // The key pressed again, or the two minutes over: the poll has none.
    shown = keyNotesToShow([], seen, host);
    seen = markKeyNotesShown(seen, shown, host);
    expect(seen[keyNoteSeenKey(host, notes[0])]).toBe('done');
    // A reading that still carried it (a cached answer) does not bring it back.
    expect(keyNotesToShow(notes, seen, host)).toEqual([]);
  });

  it('dismissed is done', () => {
    const notes = keyNotesFromStatus(xml);
    let seen = markKeyNotesShown({}, notes, host);
    seen = dismissKeyNote(seen, host, notes[0]);
    expect(keyNotesToShow(notes, seen, host)).toEqual([]);
  });

  it('another speaker chosen: the note it showed is done', () => {
    const notes = keyNotesFromStatus(xml);
    let seen = markKeyNotesShown({}, notes, host);
    seen = markKeyNotesShown(seen, [], '192.0.2.41');
    expect(keyNotesToShow(notes, seen, host)).toEqual([]);
  });

  it('a newer press of the same key is a new note', () => {
    const first = keyNotesFromStatus(xml);
    let seen = dismissKeyNote({}, host, first[0]);
    const newer = keyNotesFromStatus(status('<strKeyNote slot="3" code="not-reachable" id="1765099" ageSec="2"/>'));
    expect(keyNotesToShow(newer, seen, host)).toHaveLength(1);
  });

  it('a note that was on screen when the app last ran is done after a restart', () => {
    const notes = keyNotesFromStatus(xml);
    const before = markKeyNotesShown({}, notes, host);
    const after = seenAfterRestart(JSON.parse(JSON.stringify(before)));
    expect(keyNotesToShow(notes, after, host)).toEqual([]);
    expect(seenAfterRestart(null)).toEqual({});
    expect(seenAfterRestart({ x: 'junk' })).toEqual({});
  });

  it('keeps the record small', () => {
    let seen = {};
    for (let i = 0; i < 60; i++) seen = dismissKeyNote(seen, host, { slot: 1, id: String(1000 + i) });
    expect(Object.keys(seen)).toHaveLength(40);
    expect(seen[`${host}|1|1059`]).toBe('done');
    expect(seen[`${host}|1|1000`]).toBeUndefined();
  });
});

describe('the bundles', () => {
  it('every bundle carries every key, with its placeholders and without dashes', () => {
    const files = Object.entries(BUNDLES);
    expect(files.length).toBe(21);
    for (const [file, b] of files) {
      for (const k of KEYS) {
        expect(b[k], `${file} ${k}`).toBeTruthy();
        expect(b[k], `${file} ${k}`).not.toMatch(/[–—]| - /);
      }
      expect(b['keyNote.accountRefusedNamed'].match(/\{\{account\}\}/g), file).toHaveLength(2);
      expect(b['keyNote.dismiss'], file).toContain('{{key}}');
      for (const k of ['keyNote.noLogin', 'keyNote.accountRefusedNamed', 'keyNote.accountRefused']) {
        expect(b[k], `${file} ${k}`).toContain('(STR)');
      }
    }
  });

  it('German says du, with real umlauts', () => {
    expect(de['keyNote.notReachable']).toBe('Spotify war nicht erreichbar, deshalb hat die Taste nicht gespielt. Drück sie gleich noch einmal.');
    expect(de['keyNote.noLogin']).toContain('Wähl ihn');
    expect(de['keyNote.accountRefusedNamed']).toContain('zurückzuholen');
    expect(de['keyNote.dismiss']).toBe('Hinweis zu {{key}} schließen');
    for (const k of KEYS) expect(de[k]).not.toMatch(/Waehl|Drueck|zurueck|schliessen|Ihr |Sie /);
  });
});

describe('a refused press of a key whose own mark says something else (#1587)', () => {
  beforeEach(() => setLocale('en'));
  const note = { slot: 7, code: 'spotify-refused', id: 'n1', ageSec: 3 };

  it('a key marked "Sign in again" says the sign-in step, never Spotify support', () => {
    const w = keyNoteText(note, t, { speaker: 'Bose 1', block: { kind: 'login' } });
    expect(w.text).toBe(`${en['preset.spotifyBlocked.login']} ${en['spotify.blocked.loginStep']}`);
    expect(w.text).not.toMatch(/support/i);
  });

  it('a key saved without an account says how to save it again', () => {
    const w = keyNoteText(note, t, { block: { kind: 'noAccount' } });
    expect(w.text).toBe(`${en['preset.spotifyNoAccount.why']} ${en['preset.spotifyNoAccount.step']}`);
  });

  it('a key whose own account Spotify refuses keeps the refusal words', () => {
    const plain = keyNoteText(note, t, { speaker: 'Bose 1' });
    expect(keyNoteText(note, t, { speaker: 'Bose 1', block: { kind: 'refused' } }).text).toBe(plain.text);
  });

  it('other codes ignore the mark', () => {
    expect(refusedKeyOwnWords({ ...note, code: 'no-login' }, t, { kind: 'login' })).toBeNull();
  });
});

describe('a key whose own account is on Spotify Free (#1077)', () => {
  const read = (extra) => keyNotesFromStatus(status(note(6, 'spotify-refused', extra)))[0];

  it('says what went wrong with the key, why, and how to fix it', () => {
    const w = keyNoteText(read(' account="Grace" keyFree="1"'), t);
    expect(w.title).toBe("Can't play Key 6");
    expect(w.why).toBe("This key's account (Grace) is on Spotify Free, and Spotify blocks the Premium account signed in on this speaker.");
    expect(w.fixLabel).toBe('How to fix:');
    expect(w.text).toBe(`${w.why} ${w.fixLabel} ${w.fix}`);
  });

  it('names the account as the key does when the speaker has no name, else leaves no empty brackets', () => {
    expect(keyNoteText(read(' keyFree="1"'), t, { account: '316r7m\u2026' }).why).toContain('(316r7m\u2026)');
    for (const lang of Object.keys(BUNDLES).map((p) => p.match(/([^/]+)\.json$/)[1])) {
      setLocale(lang);
      expect(keyNoteText(read(' keyFree="1"'), t).why, lang).not.toMatch(/[(\uff08]\s*[)\uff09]|\{|undefined/);
      expect(keyNoteText(read(' account="Grace" keyFree="1"'), t).why, lang).toContain('Grace');
    }
  });

  it('comes before the key\'s own mark, and a plain refusal keeps its words', () => {
    const block = { kind: 'login' };
    expect(keyNoteText(read(' keyFree="1"'), t, { block }).title).toBe("Can't play Key 6");
    const plain = keyNoteText(read(''), t);
    expect(plain.title).toBeUndefined();
    expect(plain.text).toBe(t('spotify.accountRefused'));
  });
});

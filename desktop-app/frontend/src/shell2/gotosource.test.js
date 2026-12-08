// The UI 2.0 player's "Show in Radio / Library / Spotify" button: which tab a
// source belongs to, the folder a library play came from, the trail the
// Library opens it with, and how the button is wired into the player.
import { describe, it, expect } from 'vitest';
import { readdirSync, readFileSync } from 'node:fs';
import { fileSource, srcBetween, srcOf } from '../test/source.js';
import { navEntryFor } from './nav.js';
import {
  GO_SOURCE_LABEL_KEYS, GO_SOURCE_LIST_LABELS, RADIO_LISTS, folderFromCard, folderStack, goSourceLabelKey, goSourceListWords,
  goSourceTarget, keyFolder, sharedAlbum, splitCardFolder,
} from './gotosource.js';

const dir = new URL('../i18n/bundles/', import.meta.url);
const bundles = Object.fromEntries(readdirSync(dir).filter((f) => f.endsWith('.json'))
  .map((f) => [f.replace(/\.json$/, ''), JSON.parse(readFileSync(new URL(f, dir), 'utf8'))]));
const css = readFileSync(new URL('./shell2.css', import.meta.url), 'utf8').replace(/\r\n/g, '\n');

const UDN = 'uuid:4d696e69-444c-164e-9d41-001122334455';
const FILE = 'http://192.0.2.60:8200/MediaItems/1.flac';
const queue = (over = {}) => ({
  active: true,
  pos: 1,
  items: [{ title: 'Opening', album: 'Evening Sessions' }, { title: 'Blue Hour', album: 'Evening Sessions' }],
  url: FILE,
  card: `queue:${UDN}:c1a`,
  ...over,
});
const view = (np) => {
  const tgt = goSourceTarget(np);
  return tgt ? tgt.view : null;
};

describe('goSourceTarget: the tab a source belongs to', () => {
  it('sends a station to Radio', () => {
    // A preset key through the proxy, a station from Find stations, a native
    // station descriptor, and the speaker's own station sources.
    expect(view({ source: 'UPNP', location: 'http://192.0.2.50:8888/stream/2' })).toBe('box');
    expect(view({ source: 'INTERNET_RADIO', location: 'http://192.0.2.50:8888/stream/raw?u=aHR0cDovL3g' })).toBe('box');
    const desc = btoa(JSON.stringify({ streamUrl: 'http://192.0.2.50:8888/stream/3' })).replace(/=+$/, '');
    expect(view({ source: 'LOCAL_INTERNET_RADIO', location: `/station?data=${desc}` })).toBe('box');
    expect(view({ source: 'TUNEIN', location: '/v1/playback/station/s24896' })).toBe('box');
    expect(view({ source: 'LOCAL_INTERNET_RADIO', location: 'http://example.com/rock' })).toBe('box');
  });

  it('sends Pandora to its own list in Radio (#2374)', () => {
    // A bare "Radio" opened the page the user was already on: the press did
    // nothing. The Pandora station list is somewhere real to go.
    expect(goSourceTarget({ source: 'PANDORA', location: '167080689592705035' }))
      .toEqual({ view: 'box', folder: null, list: 'pandora' });
    expect(goSourceTarget({ source: 'pandora', location: '' }))
      .toEqual({ view: 'box', folder: null, list: 'pandora' });
    // Right after the app started a library file the speaker still names
    // Pandora: no button until it catches up.
    expect(goSourceTarget({ source: 'PANDORA', location: FILE, optimistic: true })).toBe(null);
  });

  it('has none for iHeartRadio, which no list in the app holds (#2374)', () => {
    expect(view({ source: 'IHEART', location: '' })).toBe(null);
    expect(view({ source: 'IHEART', location: 'http://example.com/live' })).toBe(null);
    expect(Object.keys(RADIO_LISTS)).toEqual(['PANDORA']);
  });

  it('sends Spotify to Spotify, STR\'s own stream and the speaker\'s own Connect', () => {
    expect(view({ source: 'UPNP', location: 'http://192.0.2.50:8888/spotify/stream-3.ogg' })).toBe('spotify');
    expect(view({ source: 'SPOTIFY', location: '/playback/container/c3BvdGlmeTpwbGF5bGlzdDox' })).toBe('spotify');
    expect(view({ source: 'SPOTIFY', location: '' })).toBe('spotify');
  });

  it('sends a folder that plays as a queue to its folder in the Library', () => {
    const tgt = goSourceTarget({ source: 'UPNP', location: 'http://192.0.2.60:8200/MediaItems/2.flac', queue: queue() });
    expect(tgt).toEqual({ view: 'library', folder: { card: `${UDN}:c1a`, title: 'Evening Sessions' } });
    // An HTTPS media server's file is relayed like a station; the queue wins.
    expect(view({ source: 'UPNP', location: 'http://192.0.2.50:8888/stream/raw?u=aHR0cHM6Ly94', queue: queue() })).toBe('library');
  });

  it('titles the folder only after an album all of the queue shares', () => {
    // A genre folder, an "All tracks" container or a playlist holds several
    // albums: the one that plays now does not name it.
    const mixed = queue({ items: [{ title: 'Opening', album: 'Evening Sessions' }, { title: 'Late Train', album: 'Night Lines' }] });
    expect(goSourceTarget({ source: 'UPNP', location: FILE, queue: mixed }))
      .toEqual({ view: 'library', folder: { card: `${UDN}:c1a`, title: '' } });
  });

  it('lets the speaker\'s own source win over a queue still running', () => {
    // A station or the speaker's own library started over a folder: the agent
    // ends its queue only a few polls later, and never while that is paused.
    expect(view({ source: 'TUNEIN', location: '/v1/playback/station/s1', queue: queue() })).toBe('box');
    expect(view({ source: 'PANDORA', location: '', queue: queue() })).toBe('box');
    expect(view({ source: 'IHEART', location: 'http://example.com/live', queue: queue() })).toBe(null);
    expect(goSourceTarget({ source: 'STORED_MUSIC', location: '1$4$12', queue: queue() }))
      .toEqual({ view: 'library', folder: null });
    expect(view({ source: 'DEEZER', location: 'deezer:track:1', queue: queue() })).toBe(null);
    // A queue left over from another speaker or from before standby.
    expect(view({ source: 'STANDBY', location: '', queue: queue() })).toBe(null);
    expect(view({ source: 'INVALID_SOURCE', location: '', queue: queue() })).toBe(null);
    expect(view({ source: 'STANDBY', location: FILE, queue: queue() })).toBe(null);
    // A single track the app or the phone page started counts only while the
    // speaker plays its very address, and never on a sleeping speaker.
    const lastLibraryPlay = { url: FILE, ref: { server_udn: UDN, parent_id: 'c1a' } };
    expect(view({ source: 'TUNEIN', location: '/v1/playback/station/s1', lastLibraryPlay })).toBe('box');
    expect(view({ source: 'STANDBY', location: FILE, lastLibraryPlay })).toBe(null);
    expect(view({ source: 'STANDBY', location: FILE, queue: { active: false, file: { url: FILE } } })).toBe(null);
  });

  it('takes a file before the speaker names its source', () => {
    expect(view({ source: '', location: FILE, queue: queue() })).toBe('library');
    expect(view({ source: '', location: '1$4$12', queue: queue() })).toBe(null);
  });

  // #2299: key 3 pressed twice (slot 9) plays the folder "_Diverse"; the
  // Library showed the folder browsed last, because the card names the key.
  const DIVERSE = { slot: 9, type: 'queue', name: '_Diverse', items: [{ url: FILE }], folder: { server_udn: UDN, container_id: '64$2$7' } };
  const KEYS = [
    { slot: 3, type: 'radio', name: 'Euro Smooth Jazz', stream_url: 'http://stream.example/jazz' },
    { slot: 8, type: 'queue', name: '_Natives Music', items: [{ url: FILE }], folder: { server_udn: UDN, container_id: '64$2$5' } },
    DIVERSE,
  ];
  const keyQueue = (over = {}) => queue({ card: 'queue:slot:9', recent_card: 'queue:slot:9:0a1b2c3d', card_slot: 9, slot_checked: true, items: [{ title: 'Evelyn', album: 'Bravo Hits Vol.82' }, { title: '2000 miles', album: 'Other' }], ...over });

  it('sends a folder started from a key to the folder the key holds', () => {
    expect(goSourceTarget({ source: 'UPNP', location: FILE, queue: keyQueue(), presets: KEYS }))
      .toEqual({ view: 'library', folder: { udn: UDN, id: '64$2$7', title: '_Diverse' } });
  });

  it('opens the Library itself for a key-started folder it cannot place', () => {
    // No keys read (yet), a key saved before keys kept their folder, a key
    // given another folder since, a key card from an older agent.
    expect(goSourceTarget({ source: 'UPNP', location: FILE, queue: keyQueue() }))
      .toEqual({ view: 'library', folder: null });
    const old = [{ ...DIVERSE, folder: undefined }];
    expect(goSourceTarget({ source: 'UPNP', location: FILE, queue: keyQueue(), presets: old }).folder).toBe(null);
    expect(goSourceTarget({ source: 'UPNP', location: FILE, queue: keyQueue({ card_slot: 0 }), presets: KEYS }).folder).toBe(null);
    expect(goSourceTarget({ source: 'UPNP', location: FILE, queue: keyQueue({ card_slot: undefined, slot_checked: undefined }), presets: KEYS }).folder)
      .toEqual({ udn: UDN, id: '64$2$7', title: '_Diverse' });
  });

  it('sends a single track the app started to the folder it was listed in', () => {
    const lastLibraryPlay = {
      url: FILE, album: 'Evening Sessions',
      ref: { server_udn: UDN, object_id: 't1', parent_id: 'c1a', title: 'Opening' },
    };
    // The track's album does not name its folder: the Library asks the server.
    expect(goSourceTarget({ source: 'UPNP', location: FILE, lastLibraryPlay }))
      .toEqual({ view: 'library', folder: { udn: UDN, id: 'c1a', title: '' } });
    // Right after the app started it the speaker may still name the station.
    expect(view({ source: 'TUNEIN', location: FILE, lastLibraryPlay, optimistic: true })).toBe('library');
    // Without its place on the server (an older play): the Library itself.
    expect(goSourceTarget({ source: 'UPNP', location: FILE, lastLibraryPlay: { url: FILE } }))
      .toEqual({ view: 'library', folder: null });
    // The speaker moved on to something else: not the track any more.
    expect(view({ source: 'UPNP', location: 'http://192.0.2.70/other.mp3', lastLibraryPlay })).toBe(null);
  });

  it('sends a lone file the phone page started to the Library', () => {
    const q = { active: false, file: { url: FILE, title: 'Opening' } };
    expect(view({ source: 'UPNP', location: FILE, queue: q })).toBe('library');
    expect(view({ source: 'UPNP', location: 'http://192.0.2.70/other.mp3', queue: q })).toBe(null);
  });

  it('sends the speaker\'s own music library to the Library', () => {
    expect(view({ source: 'STORED_MUSIC', location: '1$4$12' })).toBe('library');
  });

  it('has no tab for inputs and receivers, even with a location left over', () => {
    for (const source of ['BLUETOOTH', 'AUX', 'LOCAL', 'PRODUCT', 'AIRPLAY', 'AirPlay2']) {
      expect(view({ source, location: 'http://192.0.2.50:8888/stream/2' }), source).toBe(null);
    }
  });

  it('has none with nothing playing or a source it does not know', () => {
    expect(goSourceTarget()).toBe(null);
    expect(view({ source: 'STANDBY', location: '' })).toBe(null);
    expect(view({ source: 'INVALID_SOURCE', location: '' })).toBe(null);
    expect(view({ source: 'DEEZER', location: 'deezer:track:1' })).toBe(null);
    // A file another app pushed: STR cannot tell where it came from.
    expect(view({ source: 'UPNP', location: 'http://192.0.2.70/other.mp3' })).toBe(null);
  });

  it('waits for the speaker right after a library play while it still names a station', () => {
    expect(view({ source: 'TUNEIN', location: FILE, optimistic: true })).toBe(null);
    expect(view({ source: 'TUNEIN', location: '/v1/playback/station/s1', optimistic: true })).toBe('box');
  });
});

describe('the folder a queue card names', () => {
  it('reads a folder card and leaves a key card alone', () => {
    expect(folderFromCard(`queue:${UDN}:c1a`)).toEqual({ card: `${UDN}:c1a` });
    expect(folderFromCard('queue:slot:3')).toBe(null);
    expect(folderFromCard('')).toBe(null);
    expect(folderFromCard('radio:x')).toBe(null);
    expect(folderFromCard('queue:')).toBe(null);
  });

  it('splits server and folder at the known server, the longest first', () => {
    expect(splitCardFolder(`${UDN}:64$0$1`, [UDN])).toEqual({ udn: UDN, id: '64$0$1' });
    // A container id with colons of its own stays whole.
    expect(splitCardFolder(`${UDN}:a:b`, ['uuid:4d696e69', UDN])).toEqual({ udn: UDN, id: 'a:b' });
  });

  it('splits after the usual uuid shape when the server is not listed', () => {
    expect(splitCardFolder(`${UDN}:c1a`, [])).toEqual({ udn: UDN, id: 'c1a' });
    expect(splitCardFolder('server-1:c1a')).toEqual({ udn: 'server-1', id: 'c1a' });
    expect(splitCardFolder('nocolon')).toBe(null);
  });
});

describe('the folder a key-started queue plays', () => {
  const key = (over = {}) => ({ slot: 9, type: 'queue', name: ' _Diverse ', folder: { server_udn: UDN, container_id: '64$2$7' }, ...over });
  const q = (over = {}) => ({ active: true, card: 'queue:slot:9', card_slot: 9, slot_checked: true, ...over });

  it("is the folder the key names, under the key's name", () => {
    expect(keyFolder(q(), [key()])).toEqual({ udn: UDN, id: '64$2$7', title: '_Diverse' });
    // The slot as a string, as an older store may hand it over.
    expect(keyFolder(q(), [key({ slot: '9' })])).toEqual({ udn: UDN, id: '64$2$7', title: '_Diverse' });
  });

  it('is none for a folder card, another key, or a key that holds no folder', () => {
    expect(keyFolder(q({ card: `queue:${UDN}:c1a` }), [key()])).toBe(null);
    expect(keyFolder(q({ card: 'queue:slot:9:0a1b2c3d' }), [key()])).toBe(null);
    expect(keyFolder(q(), [key({ slot: 3 })])).toBe(null);
    expect(keyFolder(q(), [key({ type: 'radio' })])).toBe(null);
    expect(keyFolder(q(), [key({ folder: { server_udn: UDN } })])).toBe(null);
    expect(keyFolder(q(), [key({ folder: { container_id: 'x' } })])).toBe(null);
    expect(keyFolder(q(), null)).toBe(null);
    expect(keyFolder(null, [key()])).toBe(null);
  });

  it('is none once the key was given another folder (#1525)', () => {
    expect(keyFolder(q({ card_slot: 0 }), [key()])).toBe(null);
    expect(keyFolder(q({ card_slot: 4 }), [key()])).toBe(null);
  });
});

describe('the trail the Library opens a folder with', () => {
  const walked = [{ id: '0', title: 'NAS' }, { id: 'c1', title: 'Music' }, { id: 'c1a', title: 'Evening Sessions' }];

  it('takes the first known trail through the folder, cut after it', () => {
    expect(folderStack('c1a', [null, walked])).toEqual(walked);
    expect(folderStack('c1', [walked])).toEqual(walked.slice(0, 2));
    const other = [{ id: '0', title: '' }, { id: 'c9', title: 'Other' }];
    expect(folderStack('c1a', [other, walked])).toEqual(walked);
    // A copy: the Library's own stack is not changed through it.
    const got = folderStack('c1a', [walked]);
    got[2].title = 'x';
    expect(walked[2].title).toBe('Evening Sessions');
  });

  it('falls back to the server root and the folder, marked for the server to name', () => {
    expect(folderStack('c1a', [], 'Evening Sessions'))
      .toEqual([{ id: '0', title: '' }, { id: 'c1a', title: 'Evening Sessions', provisional: true }]);
    // A known trail is the user's own walk: nothing in it is a guess.
    expect(folderStack('c1a', [walked]).some((s) => s.provisional)).toBe(false);
    expect(folderStack('0', [])).toEqual([{ id: '0', title: '' }]);
    expect(folderStack('', [walked])).toBe(null);
  });
});

describe('the album a folder is titled after', () => {
  it('is the album all tracks share, and none when they differ', () => {
    expect(sharedAlbum([{ album: 'A' }, { album: ' A ' }])).toBe('A');
    expect(sharedAlbum([{ album: 'A' }, { album: 'B' }])).toBe('');
    expect(sharedAlbum([{ album: 'A' }, { title: 'no album' }])).toBe('');
    expect(sharedAlbum([])).toBe('');
    expect(sharedAlbum(null)).toBe('');
  });
});

describe('the button\'s words', () => {
  it('has a name for each tab it leads to, and only those', () => {
    expect(Object.keys(GO_SOURCE_LABEL_KEYS).sort()).toEqual(['box', 'library', 'spotify']);
    expect(goSourceLabelKey('box')).toBe('ui2.player.goRadio');
    expect(goSourceLabelKey('help')).toBe('');
  });

  it('names a list in Radio by its service, and a tab by the tab', () => {
    expect(goSourceListWords('pandora')).toBe('Pandora');
    expect(goSourceListWords('')).toBe('');
    expect(goSourceListWords(undefined)).toBe('');
    expect(goSourceLabelKey('box', 'pandora')).toBe('ui2.player.goPandora');
    expect(goSourceLabelKey('box', '')).toBe('ui2.player.goRadio');
    expect(goSourceLabelKey('box', 'nope')).toBe('ui2.player.goRadio');
  });

  for (const [code, b] of Object.entries(bundles)) {
    it(`${code}: keeps the tab's own name in the button's name, translated`, () => {
      for (const [v, key] of Object.entries(GO_SOURCE_LABEL_KEYS)) {
        const tab = b[navEntryFor(v).labelKey];
        expect(typeof b[key] === 'string' && b[key].trim(), `${code}: ${key}`).toBeTruthy();
        // What is seen (the tab's name) is part of what is heard.
        expect(b[key].toLowerCase(), `${code}: ${key}`).toContain(tab.toLowerCase());
        if (code !== 'en') expect(b[key], `${code}: ${key} is still English`).not.toBe(bundles.en[key]);
      }
    });
  }

  for (const [code, b] of Object.entries(bundles)) {
    it(`${code}: keeps the list's words in the button's name, and Radio's name too`, () => {
      const radio = b[navEntryFor('box').labelKey];
      for (const { words, key } of Object.values(GO_SOURCE_LIST_LABELS)) {
        expect(typeof b[key] === 'string' && b[key].trim(), `${code}: ${key}`).toBeTruthy();
        expect(b[key], `${code}: ${key}`).toContain(words);
        expect(b[key].toLowerCase(), `${code}: ${key}`).toContain(radio.toLowerCase());
        if (code !== 'en') expect(b[key], `${code}: ${key} is still English`).not.toBe(bundles.en[key]);
      }
    });
  }

  it('writes German with the tab\'s own name in its case', () => {
    expect(bundles.de['ui2.player.goLibrary']).toBe('In der Mediathek zeigen');
  });
});

describe('the button in the player', () => {
  it('sits next to the title line, hidden until a source has a tab', () => {
    const markup = fileSource('shell2/markup.js');
    expect(markup).toMatch(/<div class="ui2-now-line" id="ui2NowLine"><\/div>\s*<button type="button" class="u-btn u-btn--secondary ui2-go-source" id="ui2GoSource" hidden>/);
    expect(srcOf('mountShell2')).toContain('move(n.statusBar, n.fNowLine);');
    // hidden must win over the button's own display.
    expect(css).toContain('html.ui2 .ui2-go-source[hidden] { display: none; }');
  });

  it('follows the now-playing line through a hook only the shell sets', () => {
    expect(srcOf('renderNowPlayingBar')).toContain("reportHook('nowPlaying')");
    expect(srcOf('wireGoSource')).toContain("setReportHook('nowPlaying'");
    expect(srcOf('wireStatesEnv')).toContain('wireGoSource(frame);');
  });

  it('opens the tab the way a tab does, and the folder first', () => {
    const wire = srcOf('wireGoSource');
    const folder = wire.indexOf('deps.showLibraryFolder(tgt.folder)');
    const sw = wire.indexOf('deps.switchView(tgt.view)');
    expect(folder).toBeGreaterThan(0);
    expect(sw).toBeGreaterThan(folder);
    expect(fileSource('main.js')).toMatch(/mountShell2\(\{[\s\S]*?showLibraryFolder,/);
  });

  it('opens Radio on the list a target names, after the switch (#2374)', () => {
    const wire = srcOf('wireGoSource');
    const sw = wire.indexOf('deps.switchView(tgt.view)');
    const list = wire.indexOf('deps.showRadioList(tgt.list)');
    expect(list).toBeGreaterThan(sw);
    const main = fileSource('main.js');
    expect(main).toContain("showRadioList: (list) => list === 'pandora' && showPandoraList(),");
    expect(main).toContain("radioListOffered: (list) => list === 'pandora' && pandoraListOffered(),");
    // No button for a list Radio does not offer for this speaker.
    expect(srcOf('goTargetNow')).toContain('!deps.radioListOffered(tgt.list)');
    // Its words are the service's name.
    expect(srcOf('paintGoSource')).toContain('goSourceListWords(tgt.list)');
  });

  it('opens the Pandora list once, and leaves one already open as it is', () => {
    const show = srcOf('showPandoraList');
    expect(show).toContain("state.searchLastMode === 'pandora' && state.searchListOpen");
    expect(show).toContain('loadPandora()');
    expect(show).toContain("b.classList.contains('hidden')");
    expect(srcOf('pandoraListOffered')).toContain("!b.classList.contains('hidden')");
  });

  it('names itself by the tab and hides for an offline speaker', () => {
    const paint = srcOf('paintGoSource');
    expect(srcOf('goTargetNow')).toContain('box.offline');
    expect(paint).toContain("btn.setAttribute('aria-label', name)");
    expect(paint).toContain('btn.title = name');
    expect(paint).toContain('t(entry.labelKey)');
    expect(srcOf('syncShellPlayer')).toContain('paintGoSource();');
  });

  it('lets the Library take the asked-for folder before the remembered one', () => {
    expect(srcOf('openLibrary')).toContain('placePendingFolder() || libState.currentUDN');
    const load = srcOf('loadMediaServers');
    expect(load.indexOf('placePendingFolder()')).toBeGreaterThan(0);
    expect(load.indexOf('placePendingFolder()')).toBeLessThan(load.indexOf('rememberedServerUDN()'));
    // The search across every server gives way to the folder.
    const place = srcOf('placePendingFolder');
    expect(place).toContain('libState.search.active = false');
    // The server it lands on is the one the next start opens, with its path.
    expect(place).toContain('rememberServerUDN(srv.udn)');
    // A folder no walked trail leads to is named by its server.
    expect(place).toContain('fillPlacedCrumb(srv.udn, top)');
    expect(srcOf('fillPlacedCrumb')).toContain('LibraryFolder(udn, crumb.id)');
  });

  it('opens the folder once however often it is asked while the servers load', () => {
    const open = srcOf('openLibrary');
    // A search on its way is joined, not raced by a second one.
    expect(open.indexOf('await serversLoad')).toBeGreaterThan(0);
    expect(open.indexOf('await serversLoad')).toBeLessThan(open.indexOf('await loadMediaServers()'));
    const load = srcOf('loadMediaServers');
    expect(load).toContain('serversLoad = run');
    expect(load.indexOf('serversLoad = run')).toBeLessThan(load.indexOf('await ListMediaServers'));
  });

  it('drops a request the Library never got to', () => {
    // A failed search ends it, and an old one is not taken.
    expect(srcBetween('} catch (e) {\n    // No list', 'renderLibrary();')).toContain('pendingFolder = null');
    expect(srcOf('placePendingFolder')).toContain('PENDING_FOLDER_MS');
    expect(srcOf('showLibraryFolder')).toContain('at: Date.now()');
  });

  it("asks the speaker's keys for a folder a key started, at paint and at the press", () => {
    expect(srcOf('goTargetNow')).toContain('presets: state.presets');
    expect(srcOf('paintGoSource')).toContain('goTargetNow()');
    expect(srcOf('wireGoSource')).toContain('goTargetNow() || goTarget');
  });

  it('places a folder whose key names its server another way', () => {
    expect(srcOf('placePendingFolder')).toContain('sameUDN(s.udn, where.udn)');
    expect(srcOf('placePendingFolder')).toContain('playerPlaced = ');
  });

  it('follows a speaker switch only from the folder the button opened, untouched', () => {
    const on = srcOf('libraryOnPlayerFolder');
    for (const want of ['playerPlaced', 'libState.search.active', 'libState.filter']) expect(on).toContain(want);
    const note = srcOf('noteSpeakerSwitch');
    expect(note).toContain("state.view === 'library'");
    expect(note).toContain('deps.libraryOnPlayerFolder()');
    const follow = srcOf('followPlayingFolder');
    // Asked again when it acts: a step taken while it waited ends the wait.
    expect(follow).toContain('!deps.libraryOnPlayerFolder()');
    expect(follow).toContain('followUntil');
    expect(follow.indexOf('deps.showLibraryFolder(tgt.folder)')).toBeLessThan(follow.indexOf("deps.switchView('library')"));
    expect(fileSource('main.js')).toMatch(/mountShell2\(\{[\s\S]*?libraryOnPlayerFolder,/);
  });

  it('keeps no queue over a speaker switch', () => {
    expect(srcOf('resetNowPlaying')).toContain('state.queue = null');
  });
});

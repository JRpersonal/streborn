// #1325: the Library searches the whole music library of every media server
// the app knows, narrowed to All, Album, Artist or Track. The phone page's
// Find tab dropped its album, artist and track choices (#2632) and always
// searches all three; the row (title, then artist · album · server) and the
// three notes (a server that did not answer, a partial list, nothing found)
// stay the same on both.
import { describe, it, expect } from 'vitest';
import { readFileSync, readdirSync } from 'fs';
import { fileURLToPath } from 'url';
import { dirname, join } from 'path';
import { allSource, srcOf } from './test/source.js';

const here = dirname(fileURLToPath(import.meta.url));
const src = allSource();
const phone = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8');
const bundleDir = join(here, 'i18n', 'bundles');

// eslint-disable-next-line no-new-func
const note = new Function('t', 'libState', `${srcOf('librarySearchedNames')}\n${srcOf('libraryWholeSearchNote')}\nreturn libraryWholeSearchNote;`)(
  (k, v) => (v ? `${k}:${v.name || v.names}` : k), { servers: [{ udn: 'a', friendlyName: 'NAS' }, { udn: 'b', friendlyName: 'Soundbar' }] });

describe('the whole-library search', () => {
  it('offers All, Album, Artist and Track on the desktop; the phone searches all of it (#2632)', () => {
    const desktop = [...src.matchAll(/\['(any|album|artist|title)', 'library\.field/g)].map((m) => m[1]);
    const onPhone = [...phone.matchAll(/<option value="(any|album|artist|title)">/g)].map((m) => m[1]);
    expect(desktop).toEqual(['any', 'album', 'artist', 'title']);
    expect(onPhone).toEqual(['any']);
  });

  it('names the server on every row, after the artist and the album', () => {
    expect(src).toContain("[it.artist, it.album, it.server].filter(Boolean).join(' · ')");
    expect(phone).toContain("[it.artist, it.album, it.server].filter(Boolean).join(' · ')");
  });

  it('says which of the three it is, in the phone page order', () => {
    expect(note({ unanswered: ['NAS'], partial: true, items: [] })).toBe('library.wholeSearchOffline:NAS');
    expect(note({ unanswered: [], partial: true, items: [{}] })).toBe('library.wholeSearchPartial');
    // #1705: a walk cut short names its server; only too many hits asks for a more exact search.
    expect(note({ unanswered: [], incomplete: ['NAS'], partial: true, items: [{}] })).toBe('library.wholeSearchIncomplete:NAS');
    expect(note({ unanswered: ['PC'], incomplete: ['NAS'], partial: true, items: [] })).toBe('library.wholeSearchOffline:PC');
    // #2967: no hit is "no match", with the part that was searched, not a list that may be incomplete.
    expect(note({ unanswered: [], incomplete: ['NAS'], partial: true, items: [] })).toBe('library.wholeSearchNonePartial');
    expect(note({ unanswered: [], partial: false, items: [] })).toBe('library.wholeSearchNone');
    // Only one server was searched: it is named, not "your media servers" (#2967).
    expect(note({ udn: 'a', unanswered: [], partial: false, items: [] })).toBe('library.wholeSearchNoHits:NAS');
    expect(note({ unanswered: [], partial: false, items: [{}] })).toBe('');
  });

  it('sends the server a hit came from with a key saved from it', () => {
    expect(src).toContain('const source = item.server || librarySourceName();');
  });

  it('has every string in every language', () => {
    const keys = ['wholeSearchPlaceholder', 'wholeSearchBtn', 'wholeSearching', 'searchIn', 'fieldAll',
      'fieldAlbum', 'fieldArtist', 'fieldTrack', 'wholeSearchSec', 'wholeSearchNone', 'wholeSearchNonePartial',
      'wholeSearchOffline', 'wholeSearchPartial', 'wholeSearchIncomplete', 'wholeSearchClose'].map((k) => `library.${k}`);
    for (const f of readdirSync(bundleDir).filter((n) => n.endsWith('.json'))) {
      const b = JSON.parse(readFileSync(join(bundleDir, f), 'utf8'));
      for (const k of keys) expect(b[k], `${f} ${k}`).toBeTruthy();
      expect(b['library.wholeSearchOffline'], f).toContain('{{name}}');
      expect(b['library.wholeSearchIncomplete'], f).toContain('{{name}}');
    }
  });
});

// #2967: with one server open its search answers from that server alone, and
// the search row says which servers it asks.
describe('the server a search is limited to', () => {
  const run = (libState) => new Function('t', 'libState', `${srcOf('librarySearchServer')}\n${srcOf('librarySearchScopeText')}\n${srcOf('librarySearchLabel')}
    return { srv: librarySearchServer(), text: librarySearchScopeText(), label: librarySearchLabel() };`)(
    (k, v) => (v ? `${k}:${v.name}` : k), libState);
  const servers = [{ udn: 'a', friendlyName: 'NAS' }, { udn: 'b', friendlyName: 'Soundbar' }];
  const idle = { active: false, udn: '' };

  it('is the open server, and every server while none is open', () => {
    expect(run({ servers, currentUDN: 'a', search: idle })).toEqual({ srv: servers[0], text: 'library.searchesOnly:NAS', label: 'library.searchIn: NAS' });
    expect(run({ servers, currentUDN: '', search: idle })).toEqual({ srv: null, text: 'library.searchesAll', label: 'ui2.library.searchLabel' });
  });

  it('stays what the results on screen are from', () => {
    expect(run({ servers, currentUDN: 'a', search: { active: true, udn: '' } }).text).toBe('library.searchesAll');
    expect(run({ servers, currentUDN: 'b', search: { active: true, udn: 'a' } }).text).toBe('library.searchesOnly:NAS');
  });

  it('says nothing about it with one server', () => {
    expect(run({ servers: servers.slice(0, 1), currentUDN: 'a', search: idle }).text).toBe('');
  });

  it('has its lines in every language', () => {
    for (const f of readdirSync(bundleDir).filter((n) => n.endsWith('.json'))) {
      const b = JSON.parse(readFileSync(join(bundleDir, f), 'utf8'));
      expect(b['library.searchesOnly'], f).toContain('{{name}}');
      expect(b['library.searchesAll'], f).toBeTruthy();
    }
  });
});

// #1705: a search that finds nothing, or finds something on one server only,
// says which servers it asked and which of them had nothing.
describe('the servers a whole-library search asked', () => {
  const coverage = (servers, s) => new Function('t', 'libState', `${srcOf('librarySearchedNames')}\n${srcOf('libraryWholeSearchCoverage')}\nreturn libraryWholeSearchCoverage;`)(
    (k, v) => `${k}:${v.names}`, { servers })({ loading: false, items: [], unanswered: [], incomplete: [], ...s });
  const SERVERS = [{ friendlyName: 'PC one' }, { friendlyName: 'PC two' }, { friendlyName: 'NAS' }, { address: 'http://192.0.2.1:8200/' }];

  it('names every server asked, and the ones with no hit', () => {
    // Nothing anywhere: the note says so, the line only names who was asked.
    expect(coverage(SERVERS, {})).toBe('library.wholeSearchAsked:PC one, PC two, NAS, http://192.0.2.1:8200/');
    expect(coverage(SERVERS, { unanswered: ['PC one', 'PC two'] }))
      .toBe('library.wholeSearchAsked:NAS, http://192.0.2.1:8200/ library.wholeSearchNoHits:NAS, http://192.0.2.1:8200/');
    expect(coverage(SERVERS, { items: [{ server: 'NAS' }, { server: 'PC one' }] }))
      .toBe('library.wholeSearchAsked:PC one, PC two, NAS, http://192.0.2.1:8200/ library.wholeSearchNoHits:PC two, http://192.0.2.1:8200/');
  });

  it('leaves out a server that did not answer, and one cut short keeps its own note', () => {
    expect(coverage(SERVERS, { unanswered: ['PC two'], incomplete: ['NAS'], items: [{ server: 'PC one' }, { server: 'http://192.0.2.1:8200/' }] }))
      .toBe('library.wholeSearchAsked:PC one, NAS, http://192.0.2.1:8200/');
  });

  it('names only the server that was searched (#2967)', () => {
    const S = [{ udn: 'a', friendlyName: 'NAS' }, { udn: 'b', friendlyName: 'Soundbar' }];
    expect(coverage(S, { udn: 'a', items: [{ server: 'NAS' }] })).toBe('library.wholeSearchAsked:NAS');
    expect(coverage(S, { udn: 'a', partial: true, incomplete: ['NAS'] })).toBe('library.wholeSearchAsked:NAS');
    // Without a hit the note names the server already.
    expect(coverage(S, { udn: 'a' })).toBe('');
    expect(coverage(S, { udn: '', items: [{ server: 'NAS' }] })).toBe('library.wholeSearchAsked:NAS, Soundbar library.wholeSearchNoHits:Soundbar');
  });

  it('says nothing while searching or with no server', () => {
    expect(coverage(SERVERS, { loading: true })).toBe('');
    expect(coverage([], {})).toBe('');
  });

  it('shows the line in both layouts', () => {
    expect(src).toContain('library-search-coverage');
    expect(src).toContain('lib2-search-coverage');
  });
});

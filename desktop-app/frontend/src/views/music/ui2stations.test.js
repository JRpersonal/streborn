// The UI 2.0 preview's Radio (#1286 phase 2): the station rows and their
// details panel (ui2stations.js), the preview-only styles (ui2radio.css) and
// the gates that keep the current layout exactly as it was.
import { describe, it, expect } from 'vitest';
import { readdirSync, readFileSync } from 'node:fs';
import { setLocale } from '../../i18n/index.js';
import { fileSource, srcOf } from '../../test/source.js';
import {
  genreLine,
  keyHoldsStation,
  rowStatusHTML,
  stationBroken,
  stationDetails,
  stationKey,
  stationRowHTML,
  tabFor,
  discoverFiltersApply,
  clampShift,
  dragScrollSpeed,
  dropIndex,
  edgeSpeed,
  gapShift,
  isReorderKey,
  reorderKeyAction,
  revealScroll,
  reorderStep,
  reorderTarget,
  zoomFactor,
} from './ui2stations.js';
import { moveFavTo } from '../../favorder.js';

setLocale('en');

const ROCK = {
  name: 'Best Of Rock.FM', url: 'http://example.com/rock', url_resolved: 'http://example.com/rock/hi',
  stationuuid: 's1', country: 'Germany', countrycode: 'DE', bitrate: 256, votes: 4210, clicktrend: 12,
  codec: 'MP3', tags: 'rock,alternative,metal', homepage: 'https://rock.example', lastcheckok: 1,
};

describe('station rows', () => {
  const html = stationRowHTML(ROCK, 3, { speaker: 'Living Room', fav: false, open: false, status: null });

  it('names the station and the speaker in every action', () => {
    expect(html).toContain('aria-label="Play Best Of Rock.FM on Living Room"');
    expect(html).toContain('aria-label="Add Best Of Rock.FM to favorites"');
    expect(html).toContain('aria-label="Save to key: Best Of Rock.FM on Living Room"');
    expect(html).toContain('aria-label="Details of Best Of Rock.FM"');
    expect(html).toContain('title="Save to key: Best Of Rock.FM on Living Room"');
  });

  it('keeps favorite and key as two separate buttons', () => {
    expect(html).toMatch(/data-act="fav"[^>]*aria-pressed="false"/);
    expect(html).toContain('data-act="key"');
  });

  it('keeps the technical data out of the row and in the closed details panel', () => {
    const main = html.slice(0, html.indexOf('ui2-st-details'));
    for (const tech of ['256 kbit/s', 'MP3', '4.210', 'example.com/rock', 'Germany']) expect(main).not.toContain(tech);
    const details = html.slice(html.indexOf('ui2-st-details'));
    expect(details).toContain(' hidden>');
    for (const tech of ['256 kbit/s', 'MP3', '4.210', 'http://example.com/rock/hi', 'Germany', 'https://rock.example']) {
      expect(details).toContain(tech);
    }
    expect(html).toMatch(/aria-expanded="false" aria-controls="ui2StDetails3"/);
  });

  it('opens the details and shows a star when asked', () => {
    const open = stationRowHTML(ROCK, 0, { speaker: 'X', fav: true, open: true });
    expect(open).toMatch(/id="ui2StDetails0" role="region" aria-labelledby="ui2StName0">/);
    expect(open).toContain('aria-pressed="true"');
    expect(open).toContain('aria-label="Remove Best Of Rock.FM from favorites"');
  });

  // Discussion #2478: a long name stays on one line (ui2radio.css), so the
  // row keeps the whole name for hover (title) and a screen reader (text).
  it('keeps the whole name in the row, in its text and its title', () => {
    const long = { ...ROCK, name: '- TOP 100 - DJ Charts - / - REMIX DEEJAY RADIO - CLUB "RADIO" & HOUSE' };
    const row = stationRowHTML(long, 2, { speaker: 'X', fav: true, move: true });
    expect(row).toContain('<span class="ui2-st-name" id="ui2StName2" title="- TOP 100 - DJ Charts - / - REMIX DEEJAY RADIO - CLUB &quot;RADIO&quot; &amp; HOUSE">');
    expect(row).toContain('>- TOP 100 - DJ Charts - / - REMIX DEEJAY RADIO - CLUB &quot;RADIO&quot; &amp; HOUSE</span>');
  });

  it('shows the genres, at most two', () => {
    expect(genreLine(ROCK)).toBe('Rock, Alternative');
    expect(genreLine({ synthetic: true })).toBe('Play this stream URL');
    expect(genreLine({ name: 'x' })).toBe('');
  });

  // Discussion #2478: on the Favorites tab a radio station says "Radio", as a
  // library item says "Library" and a Pandora station "Pandora"; one without
  // genres had an empty second line.
  it('names a radio favourite\'s kind on the Favorites tab', () => {
    expect(genreLine(ROCK, { withKind: true })).toBe('Radio · Rock, Alternative');
    expect(genreLine({ name: 'x', url: 'http://example.com/x' }, { withKind: true })).toBe('Radio');
    expect(genreLine({ source: 'upnp', stationuuid: 'upnp:folder:1', name: 'x' }, { withKind: true })).toBe('Library');
    expect(genreLine({ source: 'pandora', location: '123', name: 'x' }, { withKind: true })).toBe('Pandora');
    const bare = { name: '- TOP 100 - DJ Charts -', url: 'http://example.com/top', stationuuid: 'top' };
    expect(stationRowHTML(bare, 0, { speaker: 'X', fav: true, move: true })).toContain('<span class="ui2-st-genre">Radio</span>');
    // Search results and the top list are all radio: no kind there.
    expect(stationRowHTML(bare, 0, { speaker: 'X', fav: true })).not.toContain('ui2-st-genre');
    expect(stationRowHTML(ROCK, 0, { speaker: 'X' })).toContain('<span class="ui2-st-genre">Rock, Alternative</span>');
    setLocale('de');
    expect(genreLine(bare, { withKind: true })).toBe('Radio');
    setLocale('en');
  });

  it('says in the row when the directory could not reach a station, in words', () => {
    const bad = { ...ROCK, lastcheckok: 0 };
    expect(stationBroken(bad)).toBe(true);
    expect(stationBroken(ROCK)).toBe(false);
    expect(stationBroken({ synthetic: true })).toBe(false);
    expect(stationRowHTML(bad, 0, {})).toContain('Not reachable at the last directory check');
    expect(stationRowHTML(bad, 0, {})).toContain('class="ui2-st is-broken"');
  });

  // #1905: favourites the directory never checked read "Not reachable".
  it('never calls a favourite broken that the directory did not check', () => {
    const library = { stationuuid: 'upnp:folder:12', name: 'Scott Stapp Collection', url: 'http://192.0.2.5:8200/x', source: 'upnp' };
    const fromRecent = { stationuuid: 'Exclusively Rush|http://stream.example/rush', name: 'Exclusively Rush', url: 'http://stream.example/rush' };
    const notYetChecked = { ...ROCK, lastcheckok: 0, lastchecktime: '' };
    expect(stationBroken(library)).toBe(false);
    expect(stationBroken(fromRecent)).toBe(false);
    expect(stationBroken(notYetChecked)).toBe(false);
    expect(stationRowHTML(library, 0, {})).not.toContain('Not reachable');
  });

  it('carries the row status as text with its kind', () => {
    expect(rowStatusHTML({ kind: 'error', text: 'Did not play <x>' }))
      .toBe('<span class="ui2-st-status is-error" role="status">Did not play &lt;x&gt;</span>');
    expect(rowStatusHTML(null)).toBe('<span class="ui2-st-status" role="status"></span>');
    expect(stationRowHTML(ROCK, 0, { status: { kind: 'ok', text: 'Playing on Kitchen' } }))
      .toContain('is-ok" role="status">Playing on Kitchen<');
  });

  it('escapes what the directory sends', () => {
    const evil = { ...ROCK, name: '<img src=x onerror=alert(1)>', homepage: 'javascript:alert(1)' };
    const out = stationRowHTML(evil, 0, { speaker: '"Kitchen"' });
    expect(out).not.toContain('<img src=x');
    expect(out).not.toContain('javascript:');
    expect(out).toContain('&quot;Kitchen&quot;');
  });
});

describe('station details', () => {
  it('lists format and bitrate even when unknown, and leaves out what is missing otherwise', () => {
    const d = stationDetails({ name: 'n', url: 'http://a/b', codec: 'UNKNOWN', hls: 1 });
    const labels = d.rows.map((r) => r[0]);
    expect(labels).toEqual(['Format', 'Bitrate', 'Last check']);
    expect(d.rows[0][1]).toBe('Unknown (HLS)');
    expect(d.rows[1][1]).toBe('Unknown');
    expect(d.stream).toBe('http://a/b');
    expect(d.website).toBe('');
  });

  it('shows the trend as a signed number', () => {
    expect(stationDetails(ROCK).rows.find((r) => r[0] === 'Trend')[1]).toBe('+12');
    expect(stationDetails({ ...ROCK, clicktrend: -3 }).rows.find((r) => r[0] === 'Trend')[1]).toBe('-3');
  });

  // Discussion #2332: a library playlist read "Format Unknown, Bitrate
  // Unknown, NOT reachable at the last check" in its details.
  it('describes a library folder favourite as what it is, with no directory check', () => {
    const rush = { stationuuid: 'queue:slot:2:9c1e22aa', name: 'Rush favorites', source: 'upnp',
      url: 'http://192.0.2.92:9790/minimserver/*/Rush/03*20Manhattan*20Project.m4a' };
    const d = stationDetails(rush);
    expect(d.rows).toEqual([['Source', 'Library'], ['Plays', 'All tracks of this playlist or folder']]);
    expect(d.streamLabel).toBe('First track');
    expect(d.stream).toBe(rush.url);
    expect(genreLine(rush)).toBe('Library');
    expect(stationBroken({ ...rush, lastcheckok: 0, lastchecktime: '2026-12-01' })).toBe(false);
    const html = stationRowHTML(rush, 0, { speaker: 'Kitchen', open: true });
    expect(html).not.toContain('NOT reachable');
    expect(html).toContain('<dt>First track</dt>');
  });

  it('describes a library track favourite with its artist, album, format and length', () => {
    const d = stationDetails({ stationuuid: 'http://nas/a.flac', source: 'upnp', name: 'Song',
      url: 'http://nas/a.flac', artist: 'Rush', album: 'Signals', durationSec: 272 });
    expect(d.rows).toEqual([['Source', 'Library'], ['Plays', 'This one track'], ['Artist', 'Rush'],
      ['Album', 'Signals'], ['Format', 'FLAC'], ['Length', '4:32']]);
    expect(d.streamLabel).toBe('File address');
  });

  it('has no directory data for a pasted stream address', () => {
    const d = stationDetails({ synthetic: true, name: 'x', url: 'http://s' });
    expect(d.rows.map((r) => r[0])).toEqual(['Format', 'Bitrate']);
  });
});

describe('helpers', () => {
  it('keys a station by uuid, else name and address', () => {
    expect(stationKey(ROCK)).toBe('s1');
    expect(stationKey({ name: 'A', url: 'u' })).toBe('A|u');
    expect(stationKey(null)).toBe('');
  });

  it('maps the search mode to a tab', () => {
    expect(tabFor('favorites')).toBe('favorites');
    for (const m of ['top', 'search', 'pandora', '', undefined]) expect(tabFor(m)).toBe('discover');
  });

  it('keeps the hidden Discover filters off the preview Favorites tab only', () => {
    expect(discoverFiltersApply(true, 'favorites')).toBe(false);
    expect(discoverFiltersApply(true, 'search')).toBe(true);
    expect(discoverFiltersApply(true, 'top')).toBe(true);
    // The current layout shows the filters above favourites and applies them.
    expect(discoverFiltersApply(false, 'favorites')).toBe(true);
  });

  it('calls a key done only when the speaker read back holds the station there', () => {
    const url = ROCK.url_resolved;
    expect(keyHoldsStation([{ slot: 2, stream_url: url, name: 'other' }], 2, ROCK, url)).toBe(true);
    expect(keyHoldsStation([{ slot: 2, stream_url: 'x', name: ROCK.name }], 2, ROCK, url)).toBe(true);
    expect(keyHoldsStation([{ slot: 3, stream_url: url, name: ROCK.name }], 2, ROCK, url)).toBe(false);
    expect(keyHoldsStation([{ slot: 2, stream_url: 'x', name: 'y' }], 2, ROCK, url)).toBe(false);
    expect(keyHoldsStation(null, 2, ROCK, url)).toBe(false);
  });
});

describe('the current layout stays as it was', () => {
  const css = readFileSync(new URL('./ui2radio.css', import.meta.url), 'utf8');

  it('scopes every rule of ui2radio.css under html.ui2 and reads only the --u-* tokens', () => {
    const noComments = css.replace(/\/\*[\s\S]*?\*\//g, '');
    const selectors = [];
    for (const m of noComments.matchAll(/([^{}]+)\{/g)) {
      const sel = m[1].trim();
      if (sel.startsWith('@')) continue;
      for (const s of sel.split(/,(?![^(]*\))/)) selectors.push(s.trim());
    }
    expect(selectors.length).toBeGreaterThan(30);
    for (const s of selectors) expect(s, s).toMatch(/^html\.ui2($|[\s.:])/);
    expect(css).not.toMatch(/var\(--c-/);
  });

  // Discussion #2478: every station row is as tall as its buttons. The name
  // and the genre line stay on one line with an ellipsis instead of wrapping;
  // an open row (details shown) unfolds the name again.
  it('keeps a station name on one line, and unfolds it in an open row', () => {
    const lf = css.replace(/\r\n/g, '\n');
    const rule = (sel) => {
      const at = lf.indexOf(`${sel} {`);
      expect(at, sel).toBeGreaterThan(-1);
      return lf.slice(at, lf.indexOf('}', at));
    };
    const oneLine = rule('html.ui2 .ui2-st-name,\nhtml.ui2 .ui2-st-genre');
    for (const decl of ['overflow: hidden;', 'white-space: nowrap;', 'text-overflow: ellipsis;']) expect(oneLine).toContain(decl);
    expect(rule('html.ui2 .ui2-st-name')).not.toContain('overflow-wrap');
    expect(rule('html.ui2 .ui2-st.is-open .ui2-st-name')).toContain('white-space: normal;');
  });

  // Discussion #2278: Search, Top list, Favorites and Pandora each wore the
  // grey fill, so all of them looked selected. Outline only until chosen;
  // the list that is showing keeps the selected fill and the accent edge.
  it('draws the search row buttons outline only, and fills only the list that is showing', () => {
    const rule = (sel) => {
      const at = css.indexOf(`${sel} {`);
      expect(at, sel).toBeGreaterThan(-1);
      return css.slice(at, css.indexOf('}', at));
    };
    const base = rule('html.ui2 #view-box .ui2-radio-bar .search-input-row .btn');
    expect(base).toContain('background: transparent;');
    expect(base).toContain('border: 1px solid var(--u-raised-edge);');
    const pressed = rule('html.ui2 #view-box .ui2-radio-bar .search-input-row .btn.mode-pressed');
    expect(pressed).toContain('background: var(--u-selected);');
    expect(pressed).toContain('border-color: var(--u-accent);');
    // The pressed rule comes after the hover rule, so hovering the chosen
    // list keeps its fill.
    expect(css.indexOf('.search-input-row .btn.mode-pressed {')).toBeGreaterThan(css.indexOf('.search-input-row .btn:hover {'));
  });

  it('hands the rows to the preview only while the shell is mounted', () => {
    const render = srcOf('renderSearchResults');
    expect(render).toMatch(/if \(state\.ui2Shell\) \{\s*renderUi2Stations\(/);
  });

  it('keeps the toast for every play failure outside the preview', () => {
    const play = srcOf('playStation', { file: 'views/music/search.js' });
    expect(play).toContain("typeof options.report === 'function' ? options.report : (msg) => showToast(msg)");
    expect(play).not.toMatch(/showToast\(t\('search\.(allSourcesFailed|tryingAlternative)'/);
  });

  it('does nothing in ui2radio.js before the shell is mounted', () => {
    const src = fileSource('views/music/ui2radio.js');
    for (const fn of ['ensureUi2Radio', 'syncUi2Keys', 'syncUi2RadioList']) {
      expect(srcOf(fn), fn).toMatch(/if \(!on\(\)(\s*\|\|\s*built)?\) return;/);
    }
    expect(src).toContain('const on = () => !!state.ui2Shell;');
  });
});

describe('strings', () => {
  const dir = new URL('../../i18n/bundles/', import.meta.url);
  const bundles = Object.fromEntries(readdirSync(dir).filter((f) => f.endsWith('.json'))
    .map((f) => [f.replace(/\.json$/, ''), JSON.parse(readFileSync(new URL(f, dir), 'utf8'))]));
  const used = new Set();
  for (const f of ['views/music/ui2radio.js', 'views/music/ui2stations.js']) {
    for (const m of fileSource(f).matchAll(/'(ui2\.[a-zA-Z.]+)'/g)) used.add(m[1]);
  }
  const placeholders = (s) => [...String(s).matchAll(/\{\{(\w+)\}\}/g)].map((m) => m[1]).sort();

  it('finds the Radio keys in the code', () => {
    expect(used.size).toBeGreaterThan(30);
  });

  for (const [code, b] of Object.entries(bundles)) {
    it(`${code} has every Radio string, translated, with the English placeholders and no dashes`, () => {
      for (const k of used) {
        expect(typeof b[k] === 'string' && b[k].trim().length > 0, `${code}: ${k}`).toBe(true);
        expect(placeholders(b[k]), `${code}: ${k}`).toEqual(placeholders(bundles.en[k]));
        expect(b[k], `${code}: ${k}`).not.toMatch(/[–—]/);
      }
      // The button shows "Save to key"; its spoken name starts with the same
      // words, so a voice command that says what it sees reaches it.
      expect(b['ui2.radio.putOnKeyName'].startsWith(b['ui2.radio.putOnKey']), code).toBe(true);
      if (code !== 'en') {
        const same = [...used].filter((k) => b[k] === bundles.en[k] && !/\{\{/.test(b[k]));
        // Words that are the same in some languages (Details, Format, Trend, ...).
        expect(same.length, `${code}: ${same.join(', ')}`).toBeLessThan(8);
      }
    });
  }

  it('writes German with real umlauts and du', () => {
    expect(bundles.de['ui2.radio.pickSub']).toBe('Wähle eine der sechs Tasten auf {{speaker}}.');
    expect(bundles.de['ui2.radio.favAdd']).toContain('hinzufügen');
  });

  // Discussion #2476: the handle's tooltip shows the two arrows instead of
  // spelling out "arrow keys", in every language, like the phone remote's.
  it('says the reorder keys with the arrow symbols in every language', () => {
    expect(bundles.en['ui2.radio.reorderHint']).toBe('Drag handle to reorder, or click entry and use ↑ / ↓ arrows');
    expect(bundles.de['ui2.radio.reorderHint']).toBe('Am Griff ziehen zum Umsortieren, oder Eintrag anklicken und mit ↑ / ↓ verschieben');
    for (const [code, b] of Object.entries(bundles)) {
      expect(b['ui2.radio.reorderHint'], code).toContain('↑ / ↓');
    }
  });
});

describe('favourite rows (#1519, #1663, #2278)', () => {
  it('moves a favourite by a drag handle left of its logo, named with the station', () => {
    const html = stationRowHTML(ROCK, 2, { speaker: 'X', fav: true, move: true });
    expect(html).toMatch(/<button type="button" class="ui2-st-grip" data-act="grip" data-i="2" aria-label="Move Best Of Rock.FM" title="Drag handle to reorder, or click entry and use ↑ \/ ↓ arrows" aria-keyshortcuts="ArrowUp ArrowDown Home End">/);
    // The six dots, decorative.
    const grip = html.slice(html.indexOf('class="ui2-st-grip"'), html.indexOf('</button>', html.indexOf('class="ui2-st-grip"')));
    expect((grip.match(/<circle /g) || []).length).toBe(6);
    expect(grip).toContain('aria-hidden="true"');
    expect(html.indexOf('ui2-st-grip')).toBeLessThan(html.indexOf('ui2-st-logo'));
    // No up and down buttons any more.
    expect(html).not.toContain('data-act="move"');
    expect(html).not.toContain('ui2-st-move');
  });

  it('has no handle outside the Favorites tab', () => {
    expect(stationRowHTML(ROCK, 0, { speaker: 'X' })).not.toContain('ui2-st-grip');
  });

  it('moves a row one place per up or down arrow key, and no other key', () => {
    expect(reorderStep('ArrowUp')).toBe(-1);
    expect(reorderStep('ArrowDown')).toBe(1);
    for (const k of ['ArrowLeft', 'ArrowRight', 'Enter', ' ', 'Home', 'Tab', '']) expect(reorderStep(k), k).toBe(0);
  });

  it('moves a row by a key within the list, and not past its ends', () => {
    // Three rows.
    expect(reorderTarget('ArrowDown', 0, 3)).toBe(1);
    expect(reorderTarget('ArrowUp', 2, 3)).toBe(1);
    expect(reorderTarget('Home', 2, 3)).toBe(0);
    expect(reorderTarget('End', 0, 3)).toBe(2);
    // Up on the first, Down on the last, Home on the first, End on the last:
    // nothing moves.
    expect(reorderTarget('ArrowUp', 0, 3)).toBe(-1);
    expect(reorderTarget('ArrowDown', 2, 3)).toBe(-1);
    expect(reorderTarget('Home', 0, 3)).toBe(-1);
    expect(reorderTarget('End', 2, 3)).toBe(-1);
    // Any other key, and a row that is not in the list, move nothing.
    for (const k of ['ArrowLeft', 'ArrowRight', 'Enter', ' ', 'Tab', 'PageDown', '']) expect(reorderTarget(k, 1, 3), k).toBe(-1);
    expect(reorderTarget('ArrowDown', 5, 3)).toBe(-1);
    expect(reorderTarget('ArrowDown', -1, 3)).toBe(-1);
    expect(reorderTarget('ArrowDown', NaN, 3)).toBe(-1);
    expect(reorderTarget('ArrowDown', 0, 0)).toBe(-1);
    // The moving keys are claimed even at an end, so the page does not scroll.
    for (const k of ['ArrowUp', 'ArrowDown', 'Home', 'End']) expect(isReorderKey(k), k).toBe(true);
    for (const k of ['ArrowLeft', 'Enter', ' ', 'Tab', 'PageUp']) expect(isReorderKey(k), k).toBe(false);
  });

  it('takes every moving key from the page, so the list never scrolls under the row (discussion #2278)', () => {
    const key = (k, mods = {}) => ({ key: k, altKey: false, ctrlKey: false, metaKey: false, shiftKey: false, ...mods });
    // The moving keys move, even at an end of the list (reorderTarget -1):
    // claimed all the same, or WebKit scrolls the whole pane on the arrow.
    for (const k of ['ArrowUp', 'ArrowDown', 'Home', 'End']) {
      expect(reorderKeyAction(key(k), false, true), k).toBe('move');
      expect(reorderKeyAction(key(k), false, false), k).toBe('move');
      // A key during a drag ends the drag and moves by the key.
      expect(reorderKeyAction(key(k), true, true), k).toBe('move');
    }
    // With a modifier the key keeps its own meaning (Shift+Arrow, Cmd+Up).
    for (const m of ['altKey', 'ctrlKey', 'metaKey', 'shiftKey']) {
      expect(reorderKeyAction(key('ArrowDown', { [m]: true }), false, true), m).toBe('');
    }
    // Escape drops a drag where it started, or else ends the selection; with
    // nothing to end it is the page's.
    expect(reorderKeyAction(key('Escape'), true, true)).toBe('drop');
    expect(reorderKeyAction(key('Escape'), false, true)).toBe('deselect');
    expect(reorderKeyAction(key('Escape'), false, false)).toBe('');
    // Every other key stays the page's (Tab, Enter, Space on the handle).
    for (const k of ['ArrowLeft', 'ArrowRight', 'Enter', ' ', 'Tab', 'PageUp', 'PageDown', '']) {
      expect(reorderKeyAction(key(k), false, true), k).toBe('');
    }
    expect(reorderKeyAction(null, false, true)).toBe('');
  });

  it('scrolls only as far as it takes to show the moved row whole (discussion #2278)', () => {
    const view = { top: 100, bottom: 600 };
    // A row in sight: no scroll at all, wherever in the view it stands.
    expect(revealScroll({ top: 120, bottom: 180 }, view, 8)).toBe(0);
    expect(revealScroll({ top: 530, bottom: 590 }, view, 8)).toBe(0);
    // Moved down past the bottom edge (the fifth of five rows in sight, cut by
    // the player): exactly the part that is hidden, plus the margin.
    expect(revealScroll({ top: 560, bottom: 620 }, view, 8)).toBe(28);
    // Moved up past the top edge: negative, by the hidden part and the margin.
    expect(revealScroll({ top: 80, bottom: 140 }, view, 8)).toBe(-28);
    // Far out of sight (End on a long list): it lands at the bottom edge.
    expect(revealScroll({ top: 2000, bottom: 2060 }, view, 8)).toBe(1468);
    // A row taller than the view shows its top.
    expect(revealScroll({ top: 300, bottom: 900 }, view, 0)).toBe(200);
    // No margin by default, and a bad one counts as none.
    expect(revealScroll({ top: 560, bottom: 620 }, view)).toBe(20);
    expect(revealScroll({ top: 560, bottom: 620 }, view, -5)).toBe(20);
    // Nothing to measure against: no scroll.
    expect(revealScroll(null, view)).toBe(0);
    expect(revealScroll({ top: 560, bottom: 620 }, null)).toBe(0);
    expect(revealScroll({ top: NaN, bottom: 620 }, view)).toBe(0);
    expect(revealScroll({ top: 560, bottom: 620 }, { top: 100, bottom: 100 })).toBe(0);
  });

  it('keeps the moved favourite selected, wherever the keys take it', () => {
    const favs = ['a', 'b', 'c', 'd'].map((id) => ({ stationuuid: id, name: id.toUpperCase(), url: `http://example.com/${id}` }));
    const id = (s) => s.stationuuid;
    let shown = favs;
    // "b" selected, moved down twice and to the top.
    let at = 1;
    for (const key of ['ArrowDown', 'ArrowDown', 'ArrowDown', 'Home', 'ArrowUp']) {
      const to = reorderTarget(key, at, shown.length);
      if (to < 0) continue;
      const m = moveFavTo(shown, shown, at, to, id);
      expect(m.changed).toBe(true);
      shown = m.kept;
      at = shown.findIndex((s) => s.stationuuid === 'b');
      expect(at, key).toBe(to);
    }
    expect(shown.map(id)).toEqual(['b', 'a', 'c', 'd']);
    // The repaint marks that one row, and only it, as the selected one.
    const html = shown.map((s, i) => stationRowHTML(s, i, { speaker: 'X', fav: true, move: true, selected: stationKey(s) === 'b' })).join('');
    expect((html.match(/ is-selected/g) || []).length).toBe(1);
    expect((html.match(/aria-current="true"/g) || []).length).toBe(1);
    expect(html).toMatch(/<li class="ui2-st is-selected" data-i="0" data-key="b" aria-current="true">/);
    // Outside the Favorites tab (no handle) nothing is selected.
    expect(stationRowHTML(shown[0], 0, { speaker: 'X', selected: true })).not.toContain('is-selected');
  });

  it('opens a gap as tall as the carried row where it will land', () => {
    // Row 1 of five carried down to index 3: rows 2 and 3 close up its place.
    expect([0, 1, 2, 3, 4].map((i) => gapShift(i, 1, 3, 50))).toEqual([0, 0, -50, -50, 0]);
    // Row 3 carried up to index 0: rows 0 to 2 step down.
    expect([0, 1, 2, 3, 4].map((i) => gapShift(i, 3, 0, 50))).toEqual([50, 50, 50, 0, 0]);
    // Not carried anywhere yet: nothing moves.
    expect([0, 1, 2].map((i) => gapShift(i, 1, 1, 50))).toEqual([0, 0, 0]);
    expect(gapShift(0, 2, 0, 0)).toBe(0);
  });

  it('drops a dragged row where the pointer is, past the middle of the rows it crossed', () => {
    // Four rows of 50px, middles at 25, 75, 125, 175; the second row (1) is carried.
    const mids = [25, 75, 125, 175];
    expect(dropIndex(mids, 10, 1)).toBe(0);
    expect(dropIndex(mids, 60, 1)).toBe(1);
    expect(dropIndex(mids, 130, 1)).toBe(2);
    expect(dropIndex(mids, 400, 1)).toBe(3);
    // The carried row's own middle never counts (it moves with the pointer).
    expect(dropIndex([25, null, 125, 175], 100, 1)).toBe(1);
    expect(dropIndex([], 100, 0)).toBe(0);
  });

  it('holds a carried row between the list\'s first and last place (discussion #2476)', () => {
    // Five rows of 50px from 0 to 250; the third (top 100) is carried.
    expect(clampShift(30, 100, 50, 0, 250)).toBe(30);
    // Far past the top: its top stops at the first row's top.
    expect(clampShift(-900, 100, 50, 0, 250)).toBe(-100);
    // Far past the bottom: its bottom stops at the last row's bottom.
    expect(clampShift(900, 100, 50, 0, 250)).toBe(100);
    // Exactly at the edges it stays there.
    expect(clampShift(-100, 100, 50, 0, 250)).toBe(-100);
    expect(clampShift(100, 100, 50, 0, 250)).toBe(100);
    // A band too narrow for the row clamps nothing.
    expect(clampShift(-900, 100, 50, 0, 40)).toBe(-900);
  });

  it('turns a shift on screen into the row\'s own pixels at every text size (discussion #2476)', () => {
    expect(zoomFactor(['1', '1', '1'])).toBe(1);
    // Large and Extra large zoom the body (style.css).
    expect(zoomFactor(['1', '1.15', '1'])).toBeCloseTo(1.15, 10);
    expect(zoomFactor(['1', '1.3', '1'])).toBeCloseTo(1.3, 10);
    // Zooms on several levels multiply.
    expect(zoomFactor(['2', '1.5'])).toBe(3);
    // Nothing readable counts as 1.
    expect(zoomFactor(['', 'normal', '0', '-1', 'NaN', undefined])).toBe(1);
    expect(zoomFactor(null)).toBe(1);
  });

  it('scrolls the list at the edges of the visible band, faster further out', () => {
    // A band from 100 to 600.
    expect(edgeSpeed(350, 100, 600)).toBe(0);
    expect(edgeSpeed(165, 100, 600)).toBe(0);
    expect(edgeSpeed(140, 100, 600)).toBeLessThan(0);
    expect(edgeSpeed(560, 100, 600)).toBeGreaterThan(0);
    expect(edgeSpeed(140, 100, 600)).toBeGreaterThan(edgeSpeed(110, 100, 600));
    // Beyond an edge (the pointer left the pane): the full speed, never more.
    expect(edgeSpeed(-200, 100, 600)).toBe(-18);
    expect(edgeSpeed(2000, 100, 600)).toBe(18);
    // A short band has a smaller zone.
    expect(edgeSpeed(150, 100, 200)).toBe(0);
    expect(edgeSpeed(105, 100, 200)).toBeLessThan(0);
  });

  it('stops scrolling once the end of the list it moves towards is in view', () => {
    const view = { top: 100, bottom: 600 };
    // The list runs past both edges: it scrolls both ways.
    expect(dragScrollSpeed(50, view, -400, 1200)).toBe(-18);
    expect(dragScrollSpeed(700, view, -400, 1200)).toBe(18);
    // Its first row is in full view: no further up; down still goes.
    expect(dragScrollSpeed(50, view, 120, 1200)).toBe(0);
    expect(dragScrollSpeed(700, view, 120, 1200)).toBe(18);
    // Its last row is in full view: no further down.
    expect(dragScrollSpeed(700, view, -400, 580)).toBe(0);
    expect(dragScrollSpeed(50, view, -400, 580)).toBe(-18);
    // In the middle nothing scrolls.
    expect(dragScrollSpeed(350, view, -400, 1200)).toBe(0);
  });

  it('wires the arrows and the drag to the same store move the buttons used', () => {
    const src = fileSource('views/music/ui2radio.js');
    expect(src).toContain('moveFavoriteTo(rows, from, to)');
    expect(src).toContain('reorderTarget(e.key, i, rows.length)');
    // A key that cannot move the row (Up on the first, Down on the last) is
    // ignored: no move, no repaint, no focus or scroll (discussion #2278).
    expect(srcOf('wireReorder', { file: 'views/music/ui2radio.js' }))
      .toMatch(/const to = reorderTarget\(e\.key, i, rows\.length\);\s*[\s\S]*?if \(to < 0\) \{[^}]*announce\([\s\S]*?return;\s*\}\s*moveFavRow\(i, to\);/);
    expect(src).toContain('dropIndex(d.mids, d.y - top, d.from)');
    expect(src).toContain('gapShift(i, d.from, to, d.h)');
    // The carried row stays inside the list, and the drag is heard on the
    // window, so a pointer that leaves the list or loses its capture goes on
    // carrying it (discussion #2476).
    const update = srcOf('dragUpdate', { file: 'views/music/ui2radio.js' });
    expect(update).toContain('clampShift(');
    // Worked out on screen, set in the row's own pixels: a larger text size
    // zooms both, and a shift set as is ran past the list (discussion #2476).
    expect(update).toMatch(/translateY\(\$\{shift \/ d\.zoom\}px\)/);
    expect(update).toMatch(/translateY\(\$\{dy \/ d\.zoom\}px\)/);
    expect(update).not.toMatch(/translateY\(\$\{(shift|dy)\}px\)/);
    expect(srcOf('slideRows', { file: 'views/music/ui2radio.js' })).toMatch(/translateY\(\$\{dy \/ zoom\}px\)/);
    const wire = srcOf('wireReorder', { file: 'views/music/ui2radio.js' });
    for (const ev of ['pointermove', 'pointerup', 'pointercancel']) expect(wire).toContain(`window.addEventListener('${ev}'`);
    expect(wire).not.toMatch(/res\.addEventListener\('pointer(move|up|cancel)'/);
    expect(wire).toMatch(/lostpointercapture[\s\S]*?!drag\.li\.isConnected\) endDrag\(false\)/);
    // A click on a row's body selects it and hands the keyboard to its
    // handle; it never plays.
    const body = srcOf('rowBodyClick', { file: 'views/music/ui2radio.js' });
    expect(body).toContain('focusQuiet(grip)');
    expect(body).not.toMatch(/playRow|playStation/);
    // The keyboard stays on the moved row's handle, and its new place is said.
    const move = srcOf('moveFavRow', { file: 'views/music/ui2radio.js' });
    expect(move).toMatch(/\.ui2-st-grip\[data-i="\$\{at\}"\][\s\S]*focusQuiet\(grip\)[\s\S]*announce\(t\('ui2\.radio\.reorderMoved'/);
    // The page stays where it was (discussion #2278): the scroll position is
    // taken before the repaint and given back after it, the list then scrolls
    // only as far as the moved row needs, and only then do the rows glide.
    expect(move).toMatch(/const kept = box \? box\.scrollTop : 0;[\s\S]*renderSearchResults\(\)[\s\S]*box\.scrollTop = kept;[\s\S]*revealIn\(box, li\)[\s\S]*slideRows\(res, before\)/);
    // No handle takes the keyboard in a way that scrolls (a bare .focus()).
    const reorder = srcOf('wireReorder', { file: 'views/music/ui2radio.js' });
    for (const fn of [body, move, reorder]) expect(fn).not.toMatch(/grip\.focus\(/);
    expect(srcOf('focusQuiet', { file: 'views/music/ui2radio.js' })).toContain('preventScroll: true');
    // Every key the list acts on is taken from the page before anything moves.
    expect(reorder).toMatch(/const act = reorderKeyAction\(e, !!drag, !!selectedKey\);\s*if \(!act\) return;[\s\S]*?e\.preventDefault\(\);[\s\S]*?moveFavRow\(/);
    expect(src).toContain("live.setAttribute('aria-live', 'polite');");
    // A finger drags the row instead of scrolling the page.
    const css = readFileSync(new URL('./ui2radio.css', import.meta.url), 'utf8');
    expect(css).toMatch(/html\.ui2 \.ui2-st-grip \{[^}]*touch-action: none;/);
    // A 44 by 44 px target around the 24px handle (discussion #2476).
    expect(css).toMatch(/html\.ui2 \.ui2-st-grip \{[^}]*position: relative;/);
    expect(css).toMatch(/html\.ui2 \.ui2-st-grip::before \{[^}]*width: 44px;[^}]*height: 44px;/);
    // The selected row's handle draws no focus ring (its row's tint says it),
    // so an arrow that cannot move the row lights nothing up.
    expect(css).toMatch(/html\.ui2 #view-box #searchResults \.ui2-st\.is-selected \.ui2-st-grip:focus-visible \{\s*outline: none !important;\s*box-shadow: none;/);
    // The gap a carried row opens is empty: no dashed frame around it.
    expect(css).not.toMatch(/ui2-st-list::before/);
    expect(css).not.toContain('--ui2-slot-');
  });

  it('shows a Pandora favourite as Pandora, never as unreachable, without stream details', () => {
    const jazz = { stationuuid: 'pandora:111', name: 'Jazz Radio', url: '', url_resolved: '', source: 'pandora', location: '111', itemType: 'stationurl' };
    expect(genreLine(jazz)).toBe('Pandora');
    expect(stationBroken(jazz)).toBe(false);
    const html = stationRowHTML(jazz, 0, { speaker: 'X', fav: true });
    expect(html).not.toContain('data-act="details"');
    expect(html).toContain('data-act="play"');
    expect(html).toContain('data-act="key"');
  });
});

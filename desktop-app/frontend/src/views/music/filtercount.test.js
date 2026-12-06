// The radio search filters behind a button (#1587): which filters count as
// set, the button's name with and without a count, and the markup of the
// button and its panel. Checked without a DOM.
import { describe, expect, it } from 'vitest';
import { setLocale, t } from '../../i18n/index.js';
import { activeFilterCount, activeSearchFilters, FILTER_DEFAULTS, filterButtonLabel } from './filtercount.js';
import { filterButtonHTML, filterPanelHTML } from './filterpanel.js';
import { musicViewMarkup } from './markup.js';

setLocale('en');

describe('activeSearchFilters', () => {
  it('counts nothing where the app starts', () => {
    expect(activeSearchFilters({ ...FILTER_DEFAULTS })).toEqual([]);
    expect(activeFilterCount({ ...FILTER_DEFAULTS })).toBe(0);
  });

  it('counts a missing state and absent checkboxes as the defaults', () => {
    expect(activeFilterCount(undefined)).toBe(0);
    expect(activeFilterCount({})).toBe(0);
  });

  it('counts country, language, genre and a minimum bitrate', () => {
    const s = { ...FILTER_DEFAULTS, searchCountry: 'DE', searchLang: 'german', searchTag: 'rock', searchMinBitrate: 192 };
    expect(activeSearchFilters(s)).toEqual(['searchCountry', 'searchLang', 'searchTag', 'searchMinBitrate']);
    expect(activeFilterCount(s)).toBe(4);
  });

  it('counts a checkbox only once it is unticked, since both start ticked', () => {
    expect(activeSearchFilters({ ...FILTER_DEFAULTS, searchOnlyOK: false })).toEqual(['searchOnlyOK']);
    expect(activeSearchFilters({ ...FILTER_DEFAULTS, searchOnlyBose: false })).toEqual(['searchOnlyBose']);
    expect(activeFilterCount({ ...FILTER_DEFAULTS, searchOnlyOK: false, searchOnlyBose: false })).toBe(2);
  });

  it('does not count the sort order, which hides no station', () => {
    expect(activeFilterCount({ ...FILTER_DEFAULTS, searchOrder: 'name' })).toBe(0);
  });

  it('reads a bitrate of 0, "0" or nothing as any bitrate', () => {
    expect(activeFilterCount({ ...FILTER_DEFAULTS, searchMinBitrate: '0' })).toBe(0);
    expect(activeFilterCount({ ...FILTER_DEFAULTS, searchMinBitrate: null })).toBe(0);
    expect(activeFilterCount({ ...FILTER_DEFAULTS, searchMinBitrate: '128' })).toBe(1);
  });

  it('starts where state.js starts', async () => {
    const { state } = await import('../../state.js');
    for (const [k, v] of Object.entries(FILTER_DEFAULTS)) {
      // The country is the saved one (empty in a fresh test run).
      expect(state[k], k).toEqual(v);
    }
  });
});

describe('filterButtonLabel', () => {
  it('is "Search filters" with nothing set', () => {
    expect(filterButtonLabel(0, t)).toBe('Search filters');
    expect(filterButtonLabel(undefined, t)).toBe('Search filters');
  });

  it('says how many are set', () => {
    expect(filterButtonLabel(1, t)).toBe('Search filters, 1 active');
    expect(filterButtonLabel(2, t)).toBe('Search filters, 2 active');
  });

  it('is translated', () => {
    setLocale('de');
    try {
      expect(filterButtonLabel(0, t)).toBe('Suchfilter');
      expect(filterButtonLabel(3, t)).toBe('Suchfilter, 3 aktiv');
    } finally {
      setLocale('en');
    }
  });
});

describe('the button and the panel', () => {
  it('the button is a named disclosure for the panel, its icon and badge silent', () => {
    const html = filterButtonHTML();
    expect(html).toMatch(/<button type="button" class="btn search-filter-btn" id="searchFilterBtn" aria-expanded="false" aria-controls="searchFilterPanel" aria-label="Search filters" title="Search filters">/);
    expect(html).toMatch(/<svg[^>]*aria-hidden="true"/);
    expect(html).toContain('<span class="search-filter-count" id="searchFilterCount" aria-hidden="true" hidden></span>');
  });

  it('the panel starts closed, is named, and ends with Reset', () => {
    const html = filterPanelHTML('<div class="search-filters"></div>');
    expect(html).toMatch(/<div class="search-filter-panel" id="searchFilterPanel" role="group" aria-label="Search filters" hidden>/);
    expect(html).toMatch(/id="searchFilterReset" aria-disabled="true">Reset filters<\/button>/);
  });

  it('the Radio markup puts the button right after the field and every filter and the genres into the panel', () => {
    const html = musicViewMarkup();
    const row = html.slice(html.indexOf('<div class="search-input-row">'), html.indexOf('id="searchFilterPanel"'));
    expect(row.indexOf('id="searchQ"')).toBeLessThan(row.indexOf('id="searchFilterBtn"'));
    expect(row.indexOf('id="searchFilterBtn"')).toBeLessThan(row.indexOf('id="searchBtn"'));
    const panel = html.slice(html.indexOf('id="searchFilterPanel"'), html.indexOf('id="searchFilterReset"'));
    for (const id of ['searchCountry', 'searchLang', 'searchOrder', 'searchBitrate', 'searchOnlyOK', 'searchOnlyBose', 'genreChips']) {
      expect(panel, id).toContain(`id="${id}"`);
    }
    // Nothing of the filters is left outside it.
    expect(row).not.toContain('search-filters');
  });
});

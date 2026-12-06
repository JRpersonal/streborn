// views/music/filtercount.js: which radio search filters are set (#1587).
//
// The filters (country, language, genre, minimum bitrate and the two
// checkboxes) live in a panel opened from a button next to the search field,
// so the Radio page fits a small laptop screen. The button shows how many of
// them are set, that is differ from FILTER_DEFAULTS (nothing narrowed, both
// checkboxes ticked), and "Reset filters" in the panel puts exactly those
// back. The language the app picks from its own language once a speaker
// answers (taxonomy.js loadStickRegion) counts too: it does narrow the top
// list and the genres. Sort is no filter: it orders the list and hides
// nothing, so it is neither counted nor reset.
//
// Pure, so the count and the button's name are checked without a DOM
// (filtercount.test.js); filterpanel.js paints them.

// FILTER_DEFAULTS is where every filter starts in state.js: all countries,
// all languages, every genre, any bitrate, only working and only
// Bose-compatible stations.
export const FILTER_DEFAULTS = Object.freeze({
  searchCountry: '',
  searchLang: '',
  searchTag: '',
  searchMinBitrate: 0,
  searchOnlyOK: true,
  searchOnlyBose: true,
});

// activeSearchFilters names the filters of s (the app state) that differ from
// FILTER_DEFAULTS, in the order the panel shows them.
export function activeSearchFilters(s) {
  const st = s || {};
  const on = [];
  if (st.searchCountry) on.push('searchCountry');
  if (st.searchLang) on.push('searchLang');
  if (st.searchTag) on.push('searchTag');
  if ((Number(st.searchMinBitrate) || 0) > 0) on.push('searchMinBitrate');
  // Absent counts as the default (ticked): only an explicit false is a change.
  if (st.searchOnlyOK === false) on.push('searchOnlyOK');
  if (st.searchOnlyBose === false) on.push('searchOnlyBose');
  return on;
}

export function activeFilterCount(s) {
  return activeSearchFilters(s).length;
}

// filterButtonLabel is the name and tooltip of the filter button: "Search
// filters", or "Search filters, 2 active" while some are set, so a screen
// reader hears what the badge shows.
export function filterButtonLabel(n, tr) {
  const count = Number(n) || 0;
  return count > 0 ? tr('search.filtersActive', { n: count }) : tr('search.filters');
}

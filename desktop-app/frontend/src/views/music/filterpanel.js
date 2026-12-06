// views/music/filterpanel.js: the radio search's filter button and the panel
// it opens (#1587).
//
// The search row keeps only the field and its lists; country, language, sort,
// bitrate, the two checkboxes and the genres sit in one panel under the row,
// opened from a funnel button right of the field. On a 13" or 14" laptop (1280
// x 800 points, the dock at the bottom, a larger text size) the filters shown
// inline pushed the end of the Radio page under the player bar. Both layouts
// share it (markup.js); the preview moves the panel into its search bar
// (ui2radio.js).
//
// An inline disclosure, not a dialog: the button says aria-expanded and
// aria-controls, opening it puts the keyboard on the first filter, Escape in
// the panel closes it and gives the keyboard back to the button. While
// filters are set, the button carries a badge with the count and says it in
// its name ("Search filters, 2 active"), and "Reset
// filters" puts them back (filtercount.js decides which those are).
//
// The selects, checkboxes and genre chips are the same elements as before with
// the same handlers (search.js mountSearch, taxonomy.js), so every stored
// choice and every result stays as it was; only where they sit changed.

import { t } from '../../i18n/index.js';
import { state } from '../../state.js';
import { $, escapeAttr, escapeHtml } from '../../utils.js';
import { activeFilterCount, filterButtonLabel } from './filtercount.js';

// A funnel, drawn in the button's text colour.
const FILTER_ICON = '<svg class="search-filter-icon" viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M3 5h18l-7 8.5V19l-4 2v-7.5z"></path></svg>';

// filterButtonHTML is the button in the search row, right of the field. Its
// name is set again by syncFilterButton once the saved filters are known.
export function filterButtonHTML() {
  const label = t('search.filters');
  return `<button type="button" class="btn search-filter-btn" id="searchFilterBtn" aria-expanded="false" aria-controls="searchFilterPanel" aria-label="${escapeAttr(label)}" title="${escapeAttr(label)}">`
    + `${FILTER_ICON}<span class="search-filter-count" id="searchFilterCount" aria-hidden="true" hidden></span></button>`;
}

// filterPanelHTML wraps the filters (filtersHTML: the selects and checkboxes,
// then the genre chips) in the panel, closed, with "Reset filters" at its end.
export function filterPanelHTML(filtersHTML) {
  return `<div class="search-filter-panel" id="searchFilterPanel" role="group" aria-label="${escapeAttr(t('search.filters'))}" hidden>
        ${filtersHTML}
        <div class="search-filter-foot">
          <button type="button" class="btn btn-mini search-filter-reset" id="searchFilterReset" aria-disabled="true">${escapeHtml(t('search.filtersReset'))}</button>
        </div>
      </div>`;
}

// syncFilterButton paints the count of the filters that are set: the badge,
// the button's name and tooltip, its active look, and whether Reset has
// anything to do. Safe to call before the view exists.
export function syncFilterButton() {
  const btn = $('searchFilterBtn');
  if (!btn) return;
  const n = activeFilterCount(state);
  const label = filterButtonLabel(n, t);
  btn.setAttribute('aria-label', label);
  btn.title = label;
  btn.classList.toggle('is-active', n > 0);
  const badge = $('searchFilterCount');
  if (badge) {
    badge.textContent = n > 0 ? String(n) : '';
    badge.hidden = n === 0;
  }
  // aria-disabled, not disabled: Reset keeps the keyboard after it was used.
  const reset = $('searchFilterReset');
  if (reset) reset.setAttribute('aria-disabled', n > 0 ? 'false' : 'true');
}

export function filterPanelOpen() {
  const panel = $('searchFilterPanel');
  return !!panel && !panel.hidden;
}

// setFilterPanelOpen opens or closes the panel. With focus, an opened panel
// takes the keyboard on its first filter and a closed one gives it back to the
// button.
export function setFilterPanelOpen(open, { focus = false } = {}) {
  const btn = $('searchFilterBtn');
  const panel = $('searchFilterPanel');
  if (!btn || !panel) return;
  panel.hidden = !open;
  btn.setAttribute('aria-expanded', open ? 'true' : 'false');
  if (!focus) return;
  const target = open ? panel.querySelector('select, input, button:not([aria-disabled="true"])') : btn;
  if (target) target.focus();
}

// The list the panel last saw (state.searchLastMode).
let lastMode = null;

// syncFilterPanelMode closes the panel when the Favorites list opens: the
// filters do not apply to the stored stations, so an open panel over them
// would read as if they did. It opens again from the button (a change there
// goes back to the directory, as a filter change always did).
export function syncFilterPanelMode(mode) {
  if (mode === 'favorites' && lastMode !== 'favorites' && filterPanelOpen()) setFilterPanelOpen(false);
  lastMode = mode;
}

// listen adds a handler where the element takes one (the checks hand in
// stand-ins without events).
const listen = (el, type, fn) => { if (el && typeof el.addEventListener === 'function') el.addEventListener(type, fn); };

// mountFilterPanel wires the button, Escape and Reset (onReset puts the
// filters back, search.js resetSearchFilters). Called once from mountSearch.
export function mountFilterPanel({ onReset } = {}) {
  const btn = $('searchFilterBtn');
  const panel = $('searchFilterPanel');
  if (!btn || !panel) return;
  lastMode = null;
  btn.onclick = () => {
    const open = !filterPanelOpen();
    setFilterPanelOpen(open, { focus: open });
  };
  const escape = (e) => {
    if (e.key !== 'Escape' || !filterPanelOpen()) return;
    e.preventDefault();
    e.stopPropagation();
    setFilterPanelOpen(false, { focus: true });
  };
  listen(btn, 'keydown', escape);
  listen(panel, 'keydown', escape);
  // A select or a checkbox changed (their own handlers ran first, on the
  // element itself), or a genre chip was pressed.
  listen(panel, 'change', syncFilterButton);
  listen(panel, 'click', (e) => {
    if (e.target && e.target.closest && e.target.closest('.chip')) syncFilterButton();
  });
  const reset = $('searchFilterReset');
  if (reset) {
    reset.onclick = () => {
      if (reset.getAttribute('aria-disabled') === 'true') return;
      if (typeof onReset === 'function') onReset();
      syncFilterButton();
    };
  }
  syncFilterButton();
}

// "Update all" is greyed out while any update runs (discussion #1587): a
// single speaker's update left it live beside the running one, and a press
// only brought an "already running" toast.
import { describe, it, expect, afterEach } from 'vitest';
import { setLocale } from '../i18n/index.js';
import { state } from '../state.js';
import { srcOf } from '../test/source.js';
import { UPDATE_ALL_BTN_ID, syncUpdateAllButton, updateAllBtnAttrs, updateRunsAnywhere } from './allbutton.js';
import { ustate } from './state.js';

setLocale('en');

function fakeDoc() {
  const btn = { disabled: false, title: '', writes: 0 };
  const watched = new Proxy(btn, {
    set(target, key, value) { if (key !== 'writes') target.writes++; target[key] = value; return true; },
  });
  return { btn, doc: { getElementById: (id) => (id === UPDATE_ALL_BTN_ID ? watched : null) } };
}

afterEach(() => {
  ustate.boxUpdateBusy = false;
  ustate.updateAllBusy = false;
  state.otaInProgress = false;
});

describe('updateRunsAnywhere', () => {
  it('holds from the first click of either run to the end of the OTA', () => {
    expect(updateRunsAnywhere()).toBe(false);
    ustate.boxUpdateBusy = true;
    expect(updateRunsAnywhere()).toBe(true);
    ustate.boxUpdateBusy = false;
    ustate.updateAllBusy = true;
    expect(updateRunsAnywhere()).toBe(true);
    ustate.updateAllBusy = false;
    state.otaInProgress = true;
    expect(updateRunsAnywhere()).toBe(true);
  });
});

describe('syncUpdateAllButton', () => {
  it('greys the button out during a single-speaker update and gives it back after', () => {
    const { btn, doc } = fakeDoc();
    ustate.boxUpdateBusy = true;
    syncUpdateAllButton(doc);
    expect(btn.disabled).toBe(true);
    expect(btn.title).toBe('An update is running.');
    ustate.boxUpdateBusy = false;
    syncUpdateAllButton(doc);
    expect(btn.disabled).toBe(false);
    expect(btn.title).toBe('');
  });

  it('greys it out for an Update all run as well', () => {
    const { btn, doc } = fakeDoc();
    ustate.updateAllBusy = true;
    syncUpdateAllButton(doc);
    expect(btn.disabled).toBe(true);
  });

  it('writes nothing when nothing changes (the progress line calls it every second)', () => {
    const { btn, doc } = fakeDoc();
    ustate.boxUpdateBusy = true;
    syncUpdateAllButton(doc);
    const writes = btn.writes;
    syncUpdateAllButton(doc);
    syncUpdateAllButton(doc);
    expect(btn.writes).toBe(writes);
  });

  it('does nothing without the button or a document', () => {
    expect(() => syncUpdateAllButton({ getElementById: () => null })).not.toThrow();
    expect(() => syncUpdateAllButton()).not.toThrow();
  });
});

describe('the update card draws it', () => {
  it('greyed out with the reason while an update runs, plain otherwise', () => {
    expect(updateAllBtnAttrs()).toBe('');
    ustate.boxUpdateBusy = true;
    expect(updateAllBtnAttrs()).toBe(' disabled title="An update is running."');
  });

  it('through updateAllBtnAttrs', () => {
    expect(srcOf('wireStatusSections')).toContain('id="settingsUpdateAllBtn"' + '${' + 'updateAllBtnAttrs()}');
  });
});

describe('both runs grey it out at the start and give it back in their finally', () => {
  for (const [name, latch] of [['doBoxUpdate', 'boxUpdateBusy'], ['updateAllBoxes', 'updateAllBusy']]) {
    it(name, () => {
      const src = srcOf(name);
      const set = src.indexOf(`ustate.${latch} = true;`);
      const clear = src.indexOf(`ustate.${latch} = false;`);
      expect(set).toBeGreaterThan(-1);
      expect(clear).toBeGreaterThan(set);
      const first = src.indexOf('syncUpdateAllButton();', set);
      expect(first).toBeGreaterThan(set);
      expect(first).toBeLessThan(src.indexOf('try {', set));
      expect(src.indexOf('syncUpdateAllButton();', clear)).toBeGreaterThan(clear);
      expect(src.slice(src.indexOf('finally {'))).toContain('syncUpdateAllButton();');
    });
  }
});

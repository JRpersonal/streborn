// The two ways into Transfer by the keys: the #presetTransferBtn button next to
// the "More key actions" menu (under the keys in the current layout, on
// Speakers > Keys and alarms in the UI 2.0 preview) and, in the preview,
// Radio's Transfer entry of that menu (#ui2KeysTransferItem). Both are
// switched on and off together and both run the very same flow (presets.js
// startTransfer), with the result line placed by the one that was pressed.
// Checked with stand-in elements, no DOM.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';

const api = vi.hoisted(() => ({
  BoxPresets: vi.fn(),
  BoxSnapshot: vi.fn(),
  CopyPresetsAcrossBoxes: vi.fn(),
  GetAppFlag: vi.fn(),
  GetPresets: vi.fn(),
  RadioSearch: vi.fn(),
  RecallBoxPreset: vi.fn(),
  SetAppFlag: vi.fn(),
  SetPreset: vi.fn(),
}));
const ui = vi.hoisted(() => ({ showToast: vi.fn(), showError: vi.fn(), confirmWarn: vi.fn() }));
const radio = vi.hoisted(() => ({ transferReport: vi.fn(() => null) }));

vi.mock('../../api.js', () => api);
vi.mock('../../utils.js', async (importOriginal) => ({
  ...(await importOriginal()),
  showToast: ui.showToast,
  showError: ui.showError,
  confirmWarn: ui.confirmWarn,
}));
vi.mock('./presettiles.js', () => ({ renderPresets: vi.fn() }));
vi.mock('./ui2radio.js', () => radio);

const KITCHEN = { host: '192.0.2.1', port: 8888, friendlyName: 'Kitchen' };
const OFFICE = { host: '192.0.2.2', port: 8888, friendlyName: 'Office' };

// A stand-in for a button: attributes, a dataset, hidden, title, onclick.
// inMenu: it sits in the menu's list (closest('[role="menu"]')).
const fakeBtn = (id, inMenu = false) => {
  const attrs = new Map([['aria-disabled', 'true']]);
  return {
    id,
    dataset: {},
    hidden: false,
    title: '',
    onclick: null,
    getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
    setAttribute: (k, v) => attrs.set(k, String(v)),
    removeAttribute: (k) => attrs.delete(k),
    hasAttribute: (k) => attrs.has(k),
    querySelector: () => null,
    closest: (sel) => (inMenu && sel === '[role="menu"]' ? { id: 'keyActionsMenu' } : null),
    focus: vi.fn(),
  };
};

let presets;
let state;
let buttons;
let keysmenu;
let t;

beforeEach(async () => {
  vi.resetModules();
  Object.values(api).forEach((f) => f.mockReset());
  Object.values(ui).forEach((f) => f.mockReset());
  radio.transferReport.mockReset();
  radio.transferReport.mockReturnValue(null);
  keysmenu = await import('./keysmenu.js');
  buttons = {
    [keysmenu.TRANSFER_BTN]: fakeBtn(keysmenu.TRANSFER_BTN),
    [keysmenu.UI2_RADIO_TRANSFER_ITEM]: fakeBtn(keysmenu.UI2_RADIO_TRANSFER_ITEM, true),
  };
  vi.stubGlobal('document', {
    getElementById: (id) => buttons[id] || null,
    querySelector: () => null,
    querySelectorAll: () => [],
  });
  ({ state } = await import('../../state.js'));
  const i18n = await import('../../i18n/index.js');
  i18n.setLocale('en');
  t = i18n.t;
  state.currentBox = KITCHEN;
  state.boxes = [KITCHEN];
  state.presets = [];
  presets = await import('./presets.js');
});

afterEach(() => {
  vi.unstubAllGlobals();
});

const classic = () => buttons.presetTransferBtn;
const radioBtn = () => buttons.ui2KeysTransferItem;

describe('the Transfer buttons are on and off together', () => {
  it('without another speaker: both off, the tooltip says why; Radio\'s entry stays in the menu', () => {
    presets.updatePresetTransferRow();
    for (const b of [classic(), radioBtn()]) {
      expect(b.getAttribute('aria-disabled')).toBe('true');
      expect(b.title).toBe(t('presets.transferNoTargets'));
    }
    expect(radioBtn().hidden).toBe(false);
  });

  it('with another speaker: both on', () => {
    state.boxes = [KITCHEN, OFFICE];
    presets.updatePresetTransferRow();
    for (const b of [classic(), radioBtn()]) {
      expect(b.getAttribute('aria-disabled')).toBe(null);
      expect(b.hasAttribute('aria-label')).toBe(false);
      // Its own tooltip, in the words of keys and speakers.
      expect(b.title).toBe(t('presets.transferTooltip'));
    }
    expect(radioBtn().hidden).toBe(false);
  });
});

describe('both Transfer buttons run the same flow', () => {
  beforeEach(() => {
    state.boxes = [KITCHEN, OFFICE];
    presets.updatePresetTransferRow();
    presets.wirePresetTransferRow();
  });

  it('wires each button once', () => {
    const first = radioBtn().onclick;
    expect(typeof classic().onclick).toBe('function');
    expect(typeof first).toBe('function');
    presets.wirePresetTransferRow();
    expect(radioBtn().onclick).toBe(first);
  });

  it.each([['the classic button', classic], ['Radio\'s menu entry', radioBtn]])('%s opens the same dialog and reports by itself', async (_, pick) => {
    ui.confirmWarn.mockResolvedValue(true);
    api.CopyPresetsAcrossBoxes.mockResolvedValue(0);
    // The chosen target of the dialog.
    document.querySelector = (sel) => (sel === '#presetXferTarget' ? { value: `${OFFICE.host}|8888` } : null);
    await pick().onclick();
    expect(ui.confirmWarn).toHaveBeenCalledTimes(1);
    expect(ui.confirmWarn.mock.calls[0][0]).toBe(t('settingsView.copyPresetsHeading'));
    expect(radio.transferReport).toHaveBeenCalledWith(pick());
    expect(api.CopyPresetsAcrossBoxes).toHaveBeenCalledWith(KITCHEN.host, 8888, OFFICE.host, 8888);
    // Back on once the copy is done.
    expect(classic().getAttribute('aria-disabled')).toBe(null);
    expect(radioBtn().getAttribute('aria-disabled')).toBe(null);
  });

  it('does nothing while off', async () => {
    radioBtn().setAttribute('aria-disabled', 'true');
    await radioBtn().onclick();
    expect(ui.confirmWarn).not.toHaveBeenCalled();
  });
});

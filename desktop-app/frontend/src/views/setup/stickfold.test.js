// The STR install stick section folds while a firmware guide is on screen.
//
// Support mail 2026-12-10: an ST10 owner on Bose firmware 9.0.41 had prepared
// the firmware ladder's stick (step 1 of 3, 14.00.33) and stood on its
// "install it on the speaker" card. Right under it the "Prepare a USB stick
// instead" section was open with the STR stick's five steps and its own
// Prepare button, and he took that for the next thing to do. Since a speaker
// that old cannot take STR before Bose's update, the section now folds while
// the guide is in use. It is closed, never removed.
import { describe, it, expect, vi, beforeEach } from 'vitest';

vi.mock('../../fwguide.js', async (importOriginal) => ({
  ...(await importOriginal()),
  wireFirmwareGuides: vi.fn(),
}));

const { foldStickSection, foldStickOnGuideUse, wireOutdatedFirmwareLinks } = await import('./installhelp.js');
const fwguide = await import('../../fwguide.js');

let els;

// result is #setupResult: hasGuide says whether a firmware guide is in it.
function resultEl(hasGuide) {
  const listeners = [];
  return {
    dataset: {},
    querySelector: (sel) => (sel === '.fw-guide' && hasGuide ? {} : null),
    addEventListener: (type, fn, capture) => listeners.push({ type, fn, capture }),
    listeners,
    click(target) { for (const l of listeners) if (l.type === 'click') l.fn({ target }); },
  };
}

// target fakes a clicked element: inGuide places it inside .fw-guide, control
// makes it (or an ancestor) a button, link or field.
function target(inGuide, control) {
  return {
    closest: (sel) => {
      if (sel === '.fw-guide') return inGuide ? {} : null;
      return control ? {} : null;
    },
  };
}

function mountDom(hasGuide) {
  els = { setupStickDetails: { open: true }, setupResult: resultEl(hasGuide) };
  globalThis.document = { getElementById: (id) => els[id] || null, querySelectorAll: () => [] };
}

beforeEach(() => {
  fwguide.wireFirmwareGuides.mockReset();
});

describe('foldStickSection', () => {
  it('closes the section and leaves it in place', () => {
    mountDom(true);
    foldStickSection();
    expect(els.setupStickDetails.open).toBe(false);
    expect(document.getElementById('setupStickDetails')).toBe(els.setupStickDetails);
  });

  it('does nothing before the setup view is mounted', () => {
    globalThis.document = { getElementById: () => null };
    expect(() => foldStickSection()).not.toThrow();
  });
});

describe('a firmware guide in the install result', () => {
  it('folds the section as soon as it is shown (install failed: firmware too old)', () => {
    mountDom(true);
    wireOutdatedFirmwareLinks();
    expect(els.setupStickDetails.open).toBe(false);
    expect(fwguide.wireFirmwareGuides).toHaveBeenCalledTimes(1);
  });

  it('leaves it open for the stick button\'s own note, then folds when the guide is used', () => {
    mountDom(true);
    wireOutdatedFirmwareLinks({ keepStickOpen: true });
    expect(els.setupStickDetails.open).toBe(true);
    // A click on plain text in the guide is not use.
    els.setupResult.click(target(true, false));
    expect(els.setupStickDetails.open).toBe(true);
    // Start, Prepare, the drive list: the guide is in use.
    els.setupResult.click(target(true, true));
    expect(els.setupStickDetails.open).toBe(false);
  });

  it('a click outside the guide leaves the section alone', () => {
    mountDom(true);
    wireOutdatedFirmwareLinks({ keepStickOpen: true });
    els.setupResult.click(target(false, true));
    expect(els.setupStickDetails.open).toBe(true);
  });

  it('listens in the capture phase, before the ladder redraws under the click', () => {
    mountDom(true);
    wireOutdatedFirmwareLinks({ keepStickOpen: true });
    expect(els.setupResult.listeners).toHaveLength(1);
    expect(els.setupResult.listeners[0].capture).toBe(true);
  });

  it('wires its listener once, however often the guide is redrawn', () => {
    mountDom(true);
    wireOutdatedFirmwareLinks({ keepStickOpen: true });
    wireOutdatedFirmwareLinks({ keepStickOpen: true });
    foldStickOnGuideUse(els.setupResult);
    expect(els.setupResult.listeners).toHaveLength(1);
  });

  it('a result without a guide does not touch the section', () => {
    mountDom(false);
    wireOutdatedFirmwareLinks();
    expect(els.setupStickDetails.open).toBe(true);
    expect(els.setupResult.listeners).toHaveLength(0);
  });
});

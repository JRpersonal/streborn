// The note under the music library list: a success goes away by itself, a
// warning and an error stay.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { setLocale } from '../../i18n/index.js';
import { state } from '../../state.js';

const enable = vi.fn();
vi.mock('../../api.js', async (importOriginal) => ({
  ...(await importOriginal()),
  ListBoxMediaServers: async () => [{ id: 'nas', friendlyName: 'NAS' }],
  EnableBoxMediaServer: (...a) => enable(...a),
}));
const { wireInfoSections } = await import('./info.js');

setLocale('en');

// holder stands in for an element whose innerHTML the view writes: every write
// makes a new first child, as in a browser.
function holder() {
  let html = '';
  return {
    style: {},
    firstElementChild: null,
    get innerHTML() { return html; },
    set innerHTML(v) { html = v; this.firstElementChild = v ? {} : null; },
  };
}

let msg, add, addAll;
beforeEach(async () => {
  vi.useFakeTimers();
  enable.mockReset().mockResolvedValue(undefined);
  add = { getAttribute: () => '0' };
  addAll = { getAttribute: () => '0' };
  msg = holder();
  const list = Object.assign(holder(), {
    querySelectorAll: (sel) => (sel === '[data-mlidx]' ? [add] : [addAll]),
  });
  const ids = { musicLibMsg: msg, musicLibList: list };
  globalThis.document = {
    getElementById: (id) => ids[id] || null,
    querySelector: () => null,
    querySelectorAll: () => [],
  };
  state.boxes = [];
  wireInfoSections({ box: { host: '192.0.2.10', port: 8888, kind: 'str' }, info: {}, s: {} });
  await vi.advanceTimersByTimeAsync(0);
});
afterEach(() => {
  vi.useRealTimers();
  delete globalThis.document;
});

describe('music library note', () => {
  for (const [name, btn, text] of [
    ['one speaker', () => add, 'needs a few minutes'],
    ['all speakers', () => addAll, 'Added on 1 speakers'],
  ]) {
    it(`${name}: the success stays long enough to read and then goes`, async () => {
      await btn().onclick();
      await vi.advanceTimersByTimeAsync(10000);
      expect(msg.innerHTML).toContain(text);
      await vi.advanceTimersByTimeAsync(20000);
      expect(msg.innerHTML).toBe('');
    });

    it(`${name}: a failure stays`, async () => {
      enable.mockRejectedValue(new Error('refused'));
      await btn().onclick();
      await vi.advanceTimersByTimeAsync(600000);
      expect(msg.innerHTML).toMatch(/setup-(err|warn)/);
    });
  }

  it('an older success does not take a newer note with it', async () => {
    await add.onclick();
    await vi.advanceTimersByTimeAsync(9000);
    enable.mockRejectedValue(new Error('refused'));
    await add.onclick();
    await vi.advanceTimersByTimeAsync(600000);
    expect(msg.innerHTML).toContain('refused');
  });
});

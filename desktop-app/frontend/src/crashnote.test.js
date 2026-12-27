import { describe, it, expect, vi } from 'vitest';
import { crashMailUrl, crashNoteHtml, mountCrashNote } from './crashnote.js';
import { setLocale, t } from './i18n/index.js';

setLocale('en');

const CRASH = { crashed: true, id: 'abc', when: '2026-01-02T03:04:05Z', system: 'macOS 27.3 (arm64)' };

function fakeEl() {
  const classes = new Set(['hidden']);
  return {
    innerHTML: '',
    onclick: null,
    classList: { add: (c) => classes.add(c), remove: (c) => classes.delete(c) },
    setAttribute() {},
    get shown() { return !classes.has('hidden'); },
  };
}

const press = (el, act, btn = { dataset: { crash: act } }) => el.onclick({ target: { closest: () => btn } });

async function mount(over = {}) {
  const el = fakeEl();
  const deps = {
    lastCrash: async () => CRASH,
    markSeen: vi.fn(async () => {}),
    saveBundle: vi.fn(async () => ({ savePath: '/tmp/str (1).zip', bytes: 1 })),
    appInfo: () => ({ version: 'v1.2.3', build: 'x1' }),
    openUrl: vi.fn(),
    showToast: vi.fn(),
    showError: vi.fn(),
    ...over,
  };
  const shown = await mountCrashNote(el, deps);
  return { el, deps, shown };
}

describe('the note after a crash', () => {
  it('stays away after a normal end, and without the binding', async () => {
    for (const lastCrash of [async () => ({ crashed: false }), async () => null, async () => { throw new Error('no binding'); }]) {
      const { el, shown } = await mount({ lastCrash });
      expect(shown).toBe(false);
      expect(el.shown).toBe(false);
    }
  });

  it('says so and does nothing by itself', async () => {
    const { el, deps } = await mount();
    expect(el.shown).toBe(true);
    expect(el.innerHTML).toBe(crashNoteHtml());
    expect(el.innerHTML).toContain(t('footer.saveLogs'));
    for (const f of ['markSeen', 'saveBundle', 'openUrl']) expect(deps[f]).not.toHaveBeenCalled();
  });

  it('ends with the close button', async () => {
    const { el, deps } = await mount();
    press(el, 'close');
    expect(el.shown).toBe(false);
    expect(deps.markSeen).toHaveBeenCalledWith('abc');
    expect(deps.saveBundle).not.toHaveBeenCalled();
  });

  it('saves, opens the mail, names the file and ends', async () => {
    const { el, deps } = await mount();
    await press(el, 'save');
    expect(deps.openUrl).toHaveBeenCalledWith(crashMailUrl(CRASH, deps.appInfo(), '/tmp/str (1).zip'));
    expect(deps.showToast.mock.calls[0][0]).toContain('/tmp/str (1).zip');
    expect(deps.markSeen).toHaveBeenCalledWith('abc');
    expect(el.shown).toBe(false);
  });

  it('stays when the save was cancelled or failed', async () => {
    for (const saveBundle of [async () => ({ savePath: '' }), async () => { throw new Error('disk full'); }]) {
      const { el, deps } = await mount({ saveBundle });
      const btn = { dataset: { crash: 'save' } };
      await press(el, 'save', btn);
      expect(el.shown).toBe(true);
      expect(btn.disabled).toBe(false);
      expect(deps.openUrl).not.toHaveBeenCalled();
      expect(deps.markSeen).not.toHaveBeenCalled();
    }
  });

  it('puts version, system and file into the mail, with no bare parenthesis', () => {
    const url = crashMailUrl(CRASH, { version: 'v1.2.3', build: 'x1' }, '/tmp/str (1).zip');
    expect(url).toMatch(/^mailto:str@sichtbar-app\.de\?subject=ST%20Reborn%20crash%20report&body=/);
    expect(url).not.toMatch(/[()]/);
    const body = decodeURIComponent(url.split('&body=')[1]);
    for (const s of ['Version: v1.2.3 x1', 'System: macOS 27.3 (arm64)', 'Crashed: 2026-01-02T03:04:05Z', '/tmp/str (1).zip']) expect(body).toContain(s);
  });
});

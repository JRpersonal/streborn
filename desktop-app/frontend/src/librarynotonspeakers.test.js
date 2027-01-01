// The line at "Add to speakers" for a media server that is on none of the
// speakers yet. Three owners on 2026-12-10 browsed straight into a server's
// folders, never pressed the button, and the server never showed on the phone
// page or in the speaker's own menu.
import { describe, it, expect, vi, beforeEach, beforeAll, afterEach } from 'vitest';
import { readFileSync } from 'node:fs';

vi.mock('./api.js', () => ({
  ProbeTrackDelivery: vi.fn(),
  ListMediaServers: vi.fn(),
  LibraryRefusedServers: vi.fn(),
  BrowseLibrary: vi.fn(),
  AddMediaServerByURL: vi.fn(),
  RemoveManualMediaServer: vi.fn(),
  PlayURL: vi.fn(),
  StartQueue: vi.fn(),
  SaveLibraryPreset: vi.fn(),
  SaveFolderPreset: vi.fn(),
  Status: vi.fn(),
  EnableBoxMediaServer: vi.fn(),
  boxFetch: vi.fn(),
}));

const { EnableBoxMediaServer } = await import('./api.js');
const { libraryNotOnSpeakersNote, libraryPutServerOnSpeakers } = await import('./views/library.js');
const { state } = await import('./state.js');
const { setLocale } = await import('./i18n/index.js');
const read = (loc) => JSON.parse(readFileSync(new URL(`./i18n/bundles/${loc}.json`, import.meta.url), 'utf8'));
const en = read('en');

const notAdded = { udn: 'uuid:nas', friendlyName: 'NAS', notOnSpeakers: true };
const speakers = [
  { host: '192.0.2.10', port: 8090, deviceID: 'AABBCCDDEEFF', friendlyName: 'Living room' },
  { host: '192.0.2.11', port: 8090, deviceID: 'AABBCCDDEE01', friendlyName: 'Kitchen' },
];

describe('the not-on-your-speakers line', () => {
  beforeAll(() => { setLocale('en'); });

  it('shows for a server on none of the speakers, in the class it is given', () => {
    const html = libraryNotOnSpeakersNote(notAdded, 'lib2-hint');
    expect(html).toContain(en['library.notOnSpeakers']);
    expect(html).toContain('class="lib2-hint"');
    expect(html).toContain('id="libNotOnSpeakers"');
  });

  it('stays away when the server is on a speaker, its state is unknown, or it is a stick', () => {
    expect(libraryNotOnSpeakersNote({ udn: 'uuid:nas', notOnSpeakers: false }, 'x')).toBe('');
    expect(libraryNotOnSpeakersNote({ udn: 'uuid:nas' }, 'x')).toBe('');
    expect(libraryNotOnSpeakersNote({ ...notAdded, usbSpeaker: 'Kitchen' }, 'x')).toBe('');
    expect(libraryNotOnSpeakersNote(null, 'x')).toBe('');
  });
});

describe('adding the server to the speakers', () => {
  let removed;
  beforeEach(() => {
    removed = false;
    globalThis.document = {
      getElementById: (id) => (id === 'libNotOnSpeakers' ? { remove: () => { removed = true; } } : null),
    };
    state.boxes = speakers;
    EnableBoxMediaServer.mockReset();
  });
  afterEach(() => {
    delete globalThis.document;
    state.boxes = [];
  });

  it('takes the line away once one speaker has it', async () => {
    const srv = { ...notAdded };
    EnableBoxMediaServer.mockRejectedValueOnce(new Error('asleep')).mockResolvedValue(undefined);
    await libraryPutServerOnSpeakers({}, srv);
    expect(removed).toBe(true);
    expect(srv.notOnSpeakers).toBe(false);
  });

  it('keeps it when no speaker took the server', async () => {
    const srv = { ...notAdded };
    EnableBoxMediaServer.mockRejectedValue(new Error('off'));
    await libraryPutServerOnSpeakers({}, srv);
    expect(removed).toBe(false);
    expect(srv.notOnSpeakers).toBe(true);
  });
});

describe('the string', () => {
  const bundles = ['de', 'fr', 'es', 'it', 'nl', 'pl', 'cs', 'tr', 'uk', 'lt', 'lv', 'ar', 'ja', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];

  it('is translated in every bundle, as one short line without dashes', () => {
    for (const loc of ['en', ...bundles]) {
      const s = read(loc)['library.notOnSpeakers'];
      expect(s, `${loc}.json`).toBeTruthy();
      if (loc !== 'en') expect(s, `${loc}.json untranslated`).not.toBe(en['library.notOnSpeakers']);
      expect(s, `${loc}.json dash`).not.toMatch(/—| - /);
      expect(s.length, `${loc}.json length`).toBeLessThan(100);
    }
  });
});

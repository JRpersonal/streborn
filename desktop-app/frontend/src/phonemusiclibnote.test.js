import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

// The note under Music library on the phone page (internal/webui/assets/
// index.html): "Added" goes away by itself, a failure stays, like in the
// desktop app. Lifted off the served page, the same way
// phonemuteglyph.test.js does it.

const here = dirname(fileURLToPath(import.meta.url));
const page = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8').replace(/\r\n/g, '\n');
const start = page.indexOf('async function toggleMusicLib(');
const src = page.slice(start, page.indexOf('\n}\n', start) + 2);

const T = { loading: 'Loading', musicLibWait: 'Added', musicLibFailed: 'Failed' };
let msg, answer, toggle;
beforeEach(() => {
  vi.useFakeTimers();
  msg = { textContent: '' };
  answer = { ok: true };
  toggle = new Function('document', 'api', 'T', 'loadMusicLib', 'loadBrowseServers',
    `var musicLibBusy = false; var musicLibNoteTimer = null;\n${src}\nreturn toggleMusicLib;`)(
    { getElementById: () => msg }, async () => answer, T, () => {}, async () => {});
});
afterEach(() => vi.useRealTimers());

const add = () => toggle({ id: 'nas' }, {});

describe('music library note on the phone page', () => {
  it('the success stays long enough to read and then goes', async () => {
    await add();
    await vi.advanceTimersByTimeAsync(10000);
    expect(msg.textContent).toBe('Added');
    await vi.advanceTimersByTimeAsync(20000);
    expect(msg.textContent).toBe('');
  });

  it('a failure stays, also right after a success', async () => {
    await add();
    await vi.advanceTimersByTimeAsync(9000);
    answer = null;
    await add();
    await vi.advanceTimersByTimeAsync(600000);
    expect(msg.textContent).toBe('Failed');
  });

  it('a second success gets its full time', async () => {
    await add();
    await vi.advanceTimersByTimeAsync(9000);
    await add();
    await vi.advanceTimersByTimeAsync(9000);
    expect(msg.textContent).toBe('Added');
  });
});

import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

// #2181: the phone remote read the speaker's level only on load and on a
// return to the page. A play that woke the speaker at its start volume 30
// left the slider at the 60 it had loaded, and one step up wrote 61. The 5 s
// status poll now carries the agent's level in X-STR-Volume and statusLevel
// puts it on the slider. Lifted off the served page like phonemuteglyph.

const here = dirname(fileURLToPath(import.meta.url));
const page = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8');

function lift(signature) {
  const start = page.indexOf(signature);
  expect(start, `${signature} missing from the phone page`).toBeGreaterThan(-1);
  const end = page.indexOf('\n}\n', start);
  return page.slice(start, end + 2);
}

const src = lift('function statusLevel(');

function load({ shown = 60, scope = 'one', grouped = false, sentAgo = 60000, touched = false, writing = false } = {}) {
  const slider = { value: String(shown) };
  const label = { textContent: String(shown) };
  const env = { volLast: shown, volScope: scope, zone: { grouped }, volSentAt: Date.now() - sentAgo };
  const fn = new Function(
    'document', 'env', 'sliderJustTouched', 'volHeld',
    `var volLast = env.volLast, volScope = env.volScope, zone = env.zone, volSentAt = env.volSentAt, GRP_VOL_SETTLE_MS = 1500;
     ${src}
     return { statusLevel, last: function(){ return volLast; } };`,
  )(
    { getElementById: (id) => (id === 'vol' ? slider : id === 'volval' ? label : null) },
    env,
    () => touched,
    (key) => key === 'self' && writing,
  );
  return { ...fn, slider, label };
}

describe('phone page level from the status poll', () => {
  it('follows a level set elsewhere, so the next step starts from it', () => {
    const p = load({ shown: 60 });
    p.statusLevel('30');
    expect(p.slider.value).toBe(30);
    expect(p.label.textContent).toBe(30);
    expect(p.last()).toBe(30);
  });

  it('keeps the slider when the agent does not know the level', () => {
    const p = load({ shown: 60 });
    p.statusLevel(null);
    p.statusLevel('');
    p.statusLevel('loud');
    expect(p.slider.value).toBe('60');
  });

  it('leaves the slider alone while the user is on it or a send settles', () => {
    const touched = load({ touched: true });
    touched.statusLevel('30');
    expect(touched.slider.value).toBe('60');
    const settling = load({ sentAgo: 200 });
    settling.statusLevel('30');
    expect(settling.slider.value).toBe('60');
  });

  it('does not touch the group slider', () => {
    const p = load({ scope: 'group', grouped: true });
    p.statusLevel('30');
    expect(p.slider.value).toBe('60');
  });

  it('leaves the slider alone while a level this page sent is on its way (#2929)', () => {
    const p = load({ shown: 20, writing: true });
    p.statusLevel('60');
    expect(p.slider.value).toBe('20');
    expect(p.last()).toBe(20);
  });
});

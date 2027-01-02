// The details of a preset key besides its name (presetdetails.js), and where
// they go since discussion #1587: the keys on the Radio screen print the name
// alone and keep the details in the name's hover title and a line for screen
// readers, the key map under Speakers > Keys and alarms prints them, and the
// Spotify account is no longer printed in green anywhere.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { presetDetails, presetDetailsText } from './presetdetails.js';
import { setLocale, t } from './i18n/index.js';
import { srcOf } from './test/source.js';

setLocale('en');

const ID = 'qm4xvp7k2rjd9ws3tfyb6n8hc';
const read = (f) => readFileSync(new URL(f, import.meta.url), 'utf8');

describe('presetDetails', () => {
  it('names the bitrate saved on a radio key, never a missing one', () => {
    expect(presetDetails({ type: 'radio', stream_url: 'http://s/x', bitrate: 320 }, null, t)).toEqual(['320 kbit/s']);
    expect(presetDetails({ type: 'radio', stream_url: 'http://s/x' }, null, t)).toEqual([]);
  });

  it('names the media server without a "from"', () => {
    expect(presetDetails({ type: 'queue', source: 'MinimServer[Eileen]' }, null, t)).toEqual(['MinimServer[Eileen]']);
  });

  it('names Pandora on a native key without a "from" and without a bitrate', () => {
    expect(presetDetails({ type: 'native', native: { source: 'PANDORA' }, bitrate: 128 }, null, t)).toEqual(['Pandora']);
    expect(presetDetails({ type: 'native', source: 'iHeartRadio' }, null, t)).toEqual(['iHeartRadio']);
  });

  it('names the Spotify account by its name, else by the start of its id', () => {
    expect(presetDetails({ type: 'spotify', account: ID }, { [ID]: 'Alex' }, t)).toEqual(['Alex']);
    expect(presetDetails({ type: 'spotify', account: ID }, {}, t)).toEqual(['Account qm4xvp…']);
    expect(presetDetails({ type: 'spotify', account: '' }, {}, t)).toEqual([]);
    // The full id never goes anywhere on screen.
    expect(presetDetails({ type: 'spotify', account: ID }, {}, t).join(' ')).not.toContain(ID);
  });

  it('says that the name is an account where nothing else does', () => {
    const named = { named: true };
    expect(presetDetails({ type: 'spotify', account: ID }, { [ID]: 'Alex' }, t, named)).toEqual(['Account: Alex']);
    expect(presetDetails({ type: 'spotify', account: 'alex.demo' }, {}, t, named)).toEqual(['Account: alex.demo']);
    // An account without a name says so already.
    expect(presetDetails({ type: 'spotify', account: ID }, {}, t, named)).toEqual(['Account qm4xvp…']);
    expect(presetDetails({ type: 'spotify', account: '' }, {}, t, named)).toEqual([]);
  });

  it('is empty for no key', () => {
    expect(presetDetails(null, null, t)).toEqual([]);
    expect(presetDetailsText([])).toBe('');
    expect(presetDetailsText(['MinimServer', '320 kbit/s'])).toBe('MinimServer · 320 kbit/s');
  });
});

describe('the keys on the Radio screen', () => {
  const tiles = srcOf('renderPresets');

  it('print the name and no detail line', () => {
    for (const cls of ['preset-bitrate', 'preset-source', 'preset-account']) expect(tiles).not.toContain(cls);
    expect(tiles).not.toContain("t('preset.sourceBadge'");
  });

  it('keep the details in the name\'s hover title and for a screen reader', () => {
    expect(tiles).toContain('const nameTitle = presetNameTitle(p.name || keyIn(i, t), details, address);');
    // The service is already a visible word beside the number, so a screen
    // reader does not hear it twice.
    expect(tiles).toContain('$' + '{presetDetailsSrHTML(details.filter((d) => d !== service))}');
    expect(srcOf('presetDetailsSrHTML')).toContain('class="preset-details visually-hidden"');
    expect(srcOf('boxKeyNameHTML')).toContain('presetDetailsSrHTML(details)');
  });
});

describe('the Spotify account', () => {
  it('has no green colour of its own left in the app', () => {
    const css = read('./style.css') + read('./views/music/ui2radio.css');
    expect(css).not.toContain('--c-spotify-text');
    expect(css).not.toContain('.preset-account');
  });
});

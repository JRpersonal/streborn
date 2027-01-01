import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import {
  NOTE_MAX, isStrIntegrationHook, sanitizeWebhookNote, webhookAutoDescription, webhookOverview, webhookSummary,
} from './webhooknote.js';

// A stand-in for i18n's t(): the key, with its parameters, so the tests see
// which text was picked.
const t = (k, p) => (p ? `${k}${JSON.stringify(p)}` : k);

const HA = 'http://192.0.2.10:8123/api/webhook/abc123';
const haEntry = { enabled: true, type: 'http', method: 'POST', url: HA, body: '{"key":"preset1","speaker":"device-id-here"}' };

describe('sanitizeWebhookNote: the agent\'s SanitizeNote in the app', () => {
  it('keeps plain words and makes everything else one safe line', () => {
    expect(sanitizeWebhookNote('Turns the lamp on')).toBe('Turns the lamp on');
    expect(sanitizeWebhookNote('  two\n\nlines\tand   gaps  ')).toBe('two lines and gaps');
    expect(sanitizeWebhookNote('<script>alert(1)</script>')).toBe('scriptalert(1)/script');
    expect(sanitizeWebhookNote('bidi\u202Eevil zero\u200Bwidth bom\uFEFFx')).toBe('bidievil zerowidth bomx');
    expect(sanitizeWebhookNote('bell\u0007end')).toBe('bell end');
    expect(sanitizeWebhookNote(null)).toBe('');
    expect(sanitizeWebhookNote(undefined)).toBe('');
  });
  it('cuts at NOTE_MAX characters, counting characters and not UTF-16 units', () => {
    expect([...sanitizeWebhookNote('ä'.repeat(300))].length).toBe(NOTE_MAX);
    expect([...sanitizeWebhookNote('😀'.repeat(300))].length).toBe(NOTE_MAX);
    const cut = sanitizeWebhookNote('ab '.repeat(60));
    expect(cut.endsWith(' ')).toBe(false);
    expect([...cut].length).toBeLessThanOrEqual(NOTE_MAX);
  });
});

describe('webhookAutoDescription: what an entry does without a note', () => {
  it('names the Home Assistant integration by its path and body', () => {
    expect(isStrIntegrationHook(haEntry)).toBe(true);
    expect(webhookAutoDescription(haEntry, t)).toBe('settingsView.webhookAutoHa');
  });
  it('treats another request to Home Assistant\'s webhook path as a plain host', () => {
    const own = { ...haEntry, body: '{"action":"toggle"}' };
    expect(isStrIntegrationHook(own)).toBe(false);
    expect(webhookAutoDescription(own, t)).toBe('192.0.2.10:8123');
    expect(webhookAutoDescription({ ...haEntry, body: 'not json' }, t)).toBe('192.0.2.10:8123');
    expect(webhookAutoDescription({ ...haEntry, url: 'http://192.0.2.10:8123/api/services/light/toggle' }, t)).toBe('192.0.2.10:8123');
  });
  it('shows the host of any other address, and the address itself when it does not parse', () => {
    expect(webhookAutoDescription({ enabled: true, url: 'https://lamp.example/on?x=1' }, t)).toBe('lamp.example');
    expect(webhookAutoDescription({ enabled: true, url: 'not a url' }, t)).toBe('not a url');
  });
  it('names Wake-on-LAN and UDP by their target', () => {
    expect(webhookAutoDescription({ type: 'wol', mac: 'AA:BB:CC:DD:EE:FF' }, t)).toBe('settingsView.webhookTypeWol AA:BB:CC:DD:EE:FF');
    expect(webhookAutoDescription({ type: 'udp', host: '192.0.2.7', port: 9000 }, t)).toBe('settingsView.webhookTypeUdp 192.0.2.7:9000');
  });
  it('prefers the user\'s note', () => {
    expect(webhookSummary({ ...haEntry, note: 'Kitchen <b>light</b>' }, t)).toEqual({ text: 'Kitchen blight/b', auto: false });
    expect(webhookSummary({ ...haEntry, note: '   ' }, t)).toEqual({ text: 'settingsView.webhookAutoHa', auto: true });
  });
});

describe('webhookOverview: the list under the key map', () => {
  it('lists the keys that send something, in remote order, the shared thumbs entry last', () => {
    const cfg = {
      thumb: { enabled: true, url: 'http://192.0.2.3/t' },
      buttons: {
        thumbsUp: { enabled: true, url: 'http://192.0.2.4/up', note: 'Like in my log' },
        preset3: { ...haEntry, note: 'Living-room lamp' },
        preset1: haEntry,
        preset2: { enabled: false, url: 'http://192.0.2.5/off' },
        aux: { enabled: true, url: '' },
        power: { enabled: true, type: 'wol', mac: 'AA:BB:CC:DD:EE:FF' },
      },
    };
    expect(webhookOverview(cfg, t)).toEqual([
      { id: 'power', label: 'Power', text: 'settingsView.webhookTypeWol AA:BB:CC:DD:EE:FF', auto: true },
      { id: 'preset1', label: 'preset.key{"n":1}', text: 'settingsView.webhookAutoHa', auto: true },
      { id: 'preset3', label: 'preset.key{"n":3}', text: 'Living-room lamp', auto: false },
      { id: 'thumbsUp', label: 'settingsView.webhookKeyThumbsUp', text: 'Like in my log', auto: false },
      { id: 'thumb', label: 'settingsView.webhookKeyThumb', text: '192.0.2.3', auto: true },
    ]);
  });
  it('is empty for an empty or odd document', () => {
    expect(webhookOverview(null, t)).toEqual([]);
    expect(webhookOverview({ thumb: 'x', buttons: [] }, t)).toEqual([]);
  });
});

describe('note strings', () => {
  const bundles = ['en', 'de', 'es', 'fr', 'it', 'nl', 'pl', 'cs', 'tr', 'uk', 'ja', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi', 'ar', 'lt', 'lv'];
  const keys = ['settingsView.webhookNoteLabel', 'settingsView.webhookNotePlaceholder', 'settingsView.webhookOverviewHeading', 'settingsView.webhookAutoHa'];
  it('are in every language, without long dashes', () => {
    for (const loc of bundles) {
      const b = JSON.parse(readFileSync(new URL(`./i18n/bundles/${loc}.json`, import.meta.url), 'utf8'));
      for (const k of keys) {
        expect(b[k], `${loc} ${k}`).toBeTruthy();
        expect(/[–—]/.test(b[k]), `${loc} ${k}`).toBe(false);
      }
    }
  });
});

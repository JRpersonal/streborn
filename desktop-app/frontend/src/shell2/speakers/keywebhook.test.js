// The key editor's Webhook tab, its pure half (keywebhook.js): which keys can
// carry a webhook, what the form starts with, and above all that a save of
// one key changes that key's entry only (read, change one, write back).
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import {
  defaultWebhookBody, keyWebhookKind, keyWebhookOn, keyWebhookSlots, normalizeWebhooks, sameKeyWebhook,
  webhookAction, webhookDraft, webhookDraftError, webhookKeyId, withKeyWebhook,
} from './keywebhook.js';

const DEV = 'device-id-here';
const HA = 'http://192.0.2.5:8123/api/webhook/abc';

// A speaker's document as Home Assistant and the remote key map left it.
const doc = () => ({
  thumb: { enabled: true, type: 'http', method: 'GET', url: 'http://192.0.2.6/thumb' },
  buttons: {
    preset1: { enabled: true, type: 'http', method: 'POST', url: HA, body: '{"key":"preset1","speaker":"device-id-here"}', content_type: 'application/json', mode: 'additional' },
    preset2: { enabled: true, type: 'wol', mac: 'AA:BB:CC:DD:EE:FF' },
    aux: { enabled: true, type: 'udp', host: '192.0.2.7', port: 9000, payload: 'on' },
    power: { enabled: false, url: 'http://192.0.2.8/p' },
    thumbsUp: { enabled: true, url: 'http://192.0.2.9/up' },
  },
  someFutureField: { kept: true },
});

describe('which keys carry a webhook', () => {
  it('knows the six keys of the first row only', () => {
    expect(webhookKeyId(1)).toBe('preset1');
    expect(webhookKeyId(6)).toBe('preset6');
    expect(webhookKeyId(7)).toBe('');
    expect(webhookKeyId(0)).toBe('');
    expect(webhookKeyId('3')).toBe('preset3');
  });
  it('lists the keys that send a request, for the badges', () => {
    expect(keyWebhookSlots(doc())).toEqual([1, 2]);
    expect(keyWebhookOn(doc(), 1)).toBe(true);
    expect(keyWebhookOn(doc(), 3)).toBe(false);
    expect(keyWebhookSlots(null)).toEqual([]);
  });
  it('tells a Wake-on-LAN or UDP entry, which the remote key map edits', () => {
    expect(keyWebhookKind(doc(), 2)).toBe('wol');
    expect(keyWebhookKind(doc(), 1)).toBe('');
    expect(keyWebhookKind(doc(), 4)).toBe('');
  });
});

describe('the form', () => {
  it('starts a new request as POST with the key and the speaker in the body', () => {
    expect(defaultWebhookBody(3, DEV)).toBe('{"key":"preset3","speaker":"device-id-here"}');
    expect(defaultWebhookBody(8, DEV)).toBe('');
    expect(webhookDraft(doc(), 3, DEV)).toEqual({
      enabled: false, url: '', method: 'POST', body: '{"key":"preset3","speaker":"device-id-here"}', mode: 'additional', note: '',
    });
  });
  it('shows a stored request as it is', () => {
    expect(webhookDraft(doc(), 1, DEV)).toEqual({
      enabled: true, url: HA, method: 'POST', body: '{"key":"preset1","speaker":"device-id-here"}', mode: 'additional', note: '',
    });
    const get = { buttons: { preset4: { enabled: true, url: 'http://192.0.2.1/x', mode: 'replace' } } };
    expect(webhookDraft(get, 4, DEV)).toMatchObject({ method: 'GET', mode: 'replace', enabled: true });
  });
  it('refuses a request switched on without an address, and an address that is not http', () => {
    expect(webhookDraftError({ enabled: true, url: '' })).toBe('whUrlRequired');
    expect(webhookDraftError({ enabled: false, url: '' })).toBe('');
    expect(webhookDraftError({ enabled: false, url: '' }, { test: true })).toBe('whUrlRequired');
    expect(webhookDraftError({ enabled: true, url: 'homeassistant.local/x' })).toBe('whUrlScheme');
    expect(webhookDraftError({ enabled: true, url: ' https://192.0.2.5/x ' })).toBe('');
  });
  it('sends no body with a GET', () => {
    expect(webhookAction({ enabled: true, url: 'http://a/b', method: 'GET', body: 'x' })).toEqual({
      enabled: true, type: 'http', method: 'GET', url: 'http://a/b', body: '', content_type: '', note: '',
    });
  });
  it('carries the note, cleaned the way the speaker keeps it, and shows the stored one', () => {
    expect(webhookAction({ enabled: true, url: 'http://a/b', note: '  Lamp\n<b>on</b>  ' }).note).toBe('Lamp bon/b');
    const cfg = { buttons: { preset2: { enabled: true, url: 'http://192.0.2.1/x', note: 'Kitchen light' } } };
    expect(webhookDraft(cfg, 2, DEV).note).toBe('Kitchen light');
    expect(webhookDraft({}, 2, DEV).note).toBe('');
  });
});

describe('withKeyWebhook: read, change one key, write back', () => {
  it('changes the chosen key and leaves every other entry, the thumbs and unknown fields untouched', () => {
    const before = doc();
    const draft = { enabled: true, url: ` ${HA}2 `, method: 'POST', body: '{"key":"preset3"}', mode: 'replace' };
    const out = withKeyWebhook(before, 3, draft);
    expect(out.buttons.preset3).toEqual({
      enabled: true, type: 'http', method: 'POST', url: `${HA}2`, body: '{"key":"preset3"}', content_type: '', note: '', mode: 'replace',
    });
    const rest = doc();
    for (const id of Object.keys(rest.buttons)) expect(out.buttons[id], id).toEqual(rest.buttons[id]);
    expect(out.thumb).toEqual(rest.thumb);
    expect(out.someFutureField).toEqual({ kept: true });
    // The document read from the speaker is not changed in place.
    expect(before).toEqual(doc());
  });
  it('keeps what an integration stored on the key and the form does not show', () => {
    const out = withKeyWebhook(doc(), 1, { enabled: false, url: HA, method: 'POST', body: '{"key":"preset1","speaker":"device-id-here"}', mode: 'additional' });
    expect(out.buttons.preset1).toEqual({ ...doc().buttons.preset1, enabled: false, note: '' });
  });
  it('takes the entry away when it is switched off and has no address', () => {
    const out = withKeyWebhook(doc(), 1, { enabled: false, url: '', method: 'POST', body: '', mode: 'additional' });
    expect(out.buttons.preset1).toBeUndefined();
    expect(Object.keys(out.buttons).sort()).toEqual(['aux', 'power', 'preset2', 'thumbsUp']);
  });
  it('changes nothing for a key pressed twice, and copes with an empty or odd document', () => {
    expect(withKeyWebhook(doc(), 9, { enabled: true, url: HA })).toEqual(normalizeWebhooks(doc()));
    expect(withKeyWebhook(null, 2, { enabled: true, url: HA, method: 'GET' })).toEqual({
      thumb: {}, buttons: { preset2: { enabled: true, type: 'http', method: 'GET', url: HA, body: '', content_type: '', note: '', mode: 'additional' } },
    });
    expect(normalizeWebhooks({ thumb: 'x', buttons: [] })).toEqual({ thumb: {}, buttons: {} });
  });
  it('confirms a save by the read-back of that one entry', () => {
    const next = withKeyWebhook(doc(), 3, { enabled: true, url: HA, method: 'POST', body: 'b', mode: 'additional' });
    // The agent leaves empty fields out of its answer.
    const back = JSON.parse(JSON.stringify(next));
    delete back.buttons.preset3.content_type;
    expect(sameKeyWebhook(back, next, 3)).toBe(true);
    expect(sameKeyWebhook(doc(), next, 3)).toBe(false);
    expect(sameKeyWebhook(doc(), doc(), 5)).toBe(true);
  });
});

describe('Webhook tab i18n', () => {
  const bundles = ['en', 'de', 'es', 'fr', 'it', 'nl', 'pl', 'cs', 'tr', 'uk', 'ja', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi', 'ar', 'lt', 'lv'];
  const read = (loc) => JSON.parse(readFileSync(new URL(`../../i18n/bundles/${loc}.json`, import.meta.url), 'utf8'));
  const en = read('en');
  const keys = Object.keys(en).filter((k) => /^ui2\.speakers\.keyEditor\.(wh|srcWebhook)|^ui2\.speakers\.speaker\.keyMapToEditor/.test(k));
  it('has every string in every language, with the same placeholders and no long dashes', () => {
    expect(keys.length).toBe(34);
    const ph = (s) => (String(s).match(/\{\{\w+\}\}/g) || []).sort().join();
    for (const loc of bundles) {
      const b = read(loc);
      for (const k of keys) {
        expect(b[k], `${loc} ${k}`).toBeTruthy();
        expect(ph(b[k]), `${loc} ${k}`).toBe(ph(en[k]));
        expect(/[–—]/.test(b[k]), `${loc} ${k}`).toBe(false);
      }
    }
  });
});

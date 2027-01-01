// The group-key helpers (#863), checked without a DOM, plus the i18n parity
// of every string the section and the key map can show.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import {
  normalizeDoc, templateFromBoxes, templateFromStored, validateTemplate,
  withTemplate, withoutTemplate, keyOf, bindKey, describeTemplate, webhookOnKey,
  validWolMac, webhookSourceOnKey, keyMapTarget, groupKeyWebhookWarnKey, groupKeyErrorBannerKey,
  webhookConfigured, sharedThumbFiresOn, groupKeyErrorBanners, mergeWebhookEdits, sameWebhookAction,
} from './groupkeys.js';

describe('mergeWebhookEdits (the remote key map saves only what it changed)', () => {
  const ha = { enabled: true, type: 'http', method: 'POST', url: 'http://192.0.2.5:8123/api/webhook/abc', body: '{"key":"preset3","speaker":"device-id-here"}', content_type: 'application/json', mode: 'additional' };
  it('keeps what the key editor saved meanwhile on a key the form only looked at', () => {
    // The form read the document before preset3 got its webhook in the key
    // editor; the user then opened preset3 on the remote (a capture of the
    // old, empty entry, written with every empty field) and changed AUX.
    const base = { thumb: {}, buttons: { aux: { enabled: false, type: 'http', url: 'http://192.0.2.6/a' } } };
    const edited = {
      thumb: { enabled: false, type: 'http', method: 'GET', url: '', body: '', content_type: '' },
      buttons: {
        aux: { enabled: true, type: 'http', method: 'GET', url: 'http://192.0.2.6/a', body: '', content_type: '' },
        preset3: { enabled: false, type: 'http', method: 'GET', url: '', body: '', content_type: '', mode: 'additional' },
      },
    };
    const fresh = { thumb: {}, buttons: { aux: base.buttons.aux, preset3: ha, power: { enabled: true, url: 'http://192.0.2.7' } }, extra: 1 };
    const out = mergeWebhookEdits(fresh, base, edited);
    expect(out.buttons.preset3).toEqual(ha);
    expect(out.buttons.power).toEqual(fresh.buttons.power);
    expect(out.buttons.aux.enabled).toBe(true);
    expect(out.thumb).toEqual({});
    expect(out.extra).toBe(1);
    // fresh itself is left alone.
    expect(fresh.buttons.aux.enabled).toBe(false);
  });
  it('writes a changed entry over the fresh one and drops one the form removed', () => {
    const base = { thumb: { enabled: true, url: 'http://x' }, buttons: { preset1: ha } };
    const edited = { thumb: { enabled: false, url: 'http://x' }, buttons: {} };
    const out = mergeWebhookEdits({ thumb: base.thumb, buttons: { preset1: ha } }, base, edited);
    expect(out.thumb.enabled).toBe(false);
    expect(out.buttons.preset1).toBeUndefined();
  });
  it('compares by what an entry sends, not by its field order or empty fields', () => {
    expect(sameWebhookAction(undefined, { enabled: false, type: 'http', method: 'GET', url: '', body: '', content_type: '' })).toBe(true);
    expect(sameWebhookAction({ url: 'http://a', enabled: true }, { enabled: true, type: 'http', method: 'get', url: 'http://a' })).toBe(true);
    expect(sameWebhookAction({ enabled: true, url: 'http://a' }, { enabled: true, url: 'http://a', mode: 'replace' })).toBe(false);
    // A changed note is a change to save; a missing and an empty one are the same.
    expect(sameWebhookAction({ enabled: true, url: 'http://a' }, { enabled: true, url: 'http://a', note: 'Lamp' })).toBe(false);
    expect(sameWebhookAction({ enabled: true, url: 'http://a' }, { enabled: true, url: 'http://a', note: '' })).toBe(true);
    expect(sameWebhookAction({ enabled: true, type: 'udp', host: 'h', port: 9 }, { enabled: true, type: 'udp', host: 'h', port: 9, payload_enc: 'text' })).toBe(true);
  });
});

const living = { deviceID: 'AAAA', host: '192.0.2.10', friendlyName: 'Living room' };
const kitchen = { deviceID: 'BBBB', host: '192.0.2.11', friendlyName: 'Kitchen' };
const office = { deviceID: 'CCCC', host: '192.0.2.12', friendlyName: 'Office' };

describe('normalizeDoc', () => {
  it('accepts nothing, an older agent, and a full document', () => {
    expect(normalizeDoc(null)).toEqual({ templates: [], bindings: {} });
    expect(normalizeDoc({})).toEqual({ templates: [], bindings: {} });
    const d = normalizeDoc({
      templates: [{ name: 'Evening', master: { deviceID: 'AAAA', ip: '192.0.2.10' }, members: [{ deviceID: 'BBBB' }, {}], permanent: 1 }],
      bindings: { thumbsUp: 'Evening', thumbsDown: 'Gone', prev: 'Evening' },
    });
    expect(d.templates).toHaveLength(1);
    expect(d.templates[0].members).toEqual([{ deviceID: 'BBBB', ip: '', name: '' }]);
    expect(d.templates[0].permanent).toBe(true);
    // A binding to a template that does not exist, or on a key that cannot
    // carry a group, is dropped instead of rendered.
    expect(d.bindings).toEqual({ thumbsUp: 'Evening' });
  });
});

describe('templates', () => {
  it('builds one from the composed selection and from a stored permanent group', () => {
    const t = templateFromBoxes({ name: ' Evening ', master: living, members: [kitchen, office], permanent: false });
    expect(t.name).toBe('Evening');
    expect(t.master).toEqual({ deviceID: 'AAAA', ip: '192.0.2.10', name: 'Living room' });
    expect(t.members.map(m => m.ip)).toEqual(['192.0.2.11', '192.0.2.12']);
    expect(t.permanent).toBe(false);
    const s = templateFromStored({ masterBox: living, members: [{ box: kitchen, ip: '192.0.2.11', name: '' }, { box: null, ip: '192.0.2.99', name: 'Attic' }] }, 'Night');
    expect(s.permanent).toBe(true);
    expect(s.members).toEqual([
      { deviceID: 'BBBB', ip: '192.0.2.11', name: 'Kitchen' },
      { deviceID: '', ip: '192.0.2.99', name: 'Attic' },
    ]);
  });

  it('refuses a nameless, memberless or duplicate template', () => {
    const doc = { templates: [templateFromBoxes({ name: 'Evening', master: living, members: [kitchen] })], bindings: {} };
    expect(validateTemplate(templateFromBoxes({ name: '', master: living, members: [kitchen] }), doc)).toBe('multiroom.groupKeysNameRequired');
    expect(validateTemplate(templateFromBoxes({ name: 'Night', master: living, members: [] }), doc)).toBe('multiroom.groupKeysNeedGroup');
    expect(validateTemplate(templateFromBoxes({ name: 'evening', master: living, members: [kitchen] }), doc)).toBe('multiroom.groupKeysDuplicateName');
    expect(validateTemplate(templateFromBoxes({ name: 'Night', master: living, members: [kitchen] }), doc)).toBe('');
  });

  it('adds, binds, rebinds and removes without ever leaving a dangling binding', () => {
    let doc = { templates: [], bindings: {} };
    doc = withTemplate(doc, templateFromBoxes({ name: 'Evening', master: living, members: [kitchen] }));
    doc = withTemplate(doc, templateFromBoxes({ name: 'Party', master: kitchen, members: [living, office] }));
    doc = bindKey(doc, 'Evening', 'thumbsUp');
    expect(keyOf(doc, 'Evening')).toBe('thumbsUp');
    // The other template takes the same key: the first one loses it.
    doc = bindKey(doc, 'Party', 'thumbsUp');
    expect(doc.bindings).toEqual({ thumbsUp: 'Party' });
    expect(keyOf(doc, 'Evening')).toBe('');
    // A template moves keys: its old key is freed.
    doc = bindKey(doc, 'Party', 'thumbsDown');
    expect(doc.bindings).toEqual({ thumbsDown: 'Party' });
    // Unbinding.
    doc = bindKey(doc, 'Party', '');
    expect(doc.bindings).toEqual({});
    doc = bindKey(doc, 'Party', 'thumbsDown');
    doc = withoutTemplate(doc, 'Party');
    expect(doc.templates.map(t => t.name)).toEqual(['Evening']);
    expect(doc.bindings).toEqual({});
    // Bogus keys never land in the document.
    expect(bindKey(doc, 'Evening', 'prev').bindings).toEqual({});
  });

  it('describes a template with the freshest speaker names', () => {
    const t = templateFromBoxes({ name: 'Evening', master: living, members: [kitchen, { deviceID: 'ZZZZ', host: '192.0.2.50', friendlyName: 'Old name' }] });
    const renamed = { ...kitchen, friendlyName: 'Cuisine' };
    expect(describeTemplate(t, [living, renamed])).toBe('Living room + Cuisine, Old name');
    // Without a discovered box the stored name stands; without that, the address.
    expect(describeTemplate({ master: { ip: '192.0.2.1' }, members: [{ name: 'Attic' }] }, [])).toBe('192.0.2.1 + Attic');
  });
});

describe('webhookOnKey', () => {
  it('sees a per-key trigger and the legacy shared thumbs action', () => {
    expect(webhookOnKey(null, 'thumbsUp')).toBe(false);
    expect(webhookOnKey({ buttons: { thumbsUp: { enabled: true, url: 'http://x' } } }, 'thumbsUp')).toBe(true);
    expect(webhookOnKey({ buttons: { thumbsUp: { enabled: false, url: 'http://x' } } }, 'thumbsUp')).toBe(false);
    expect(webhookOnKey({ thumb: { enabled: true, url: 'http://x' } }, 'thumbsDown')).toBe(true);
    expect(webhookOnKey({ thumb: { enabled: true, url: 'http://x' } }, 'prev')).toBe(false);
    expect(webhookOnKey({ buttons: { thumbsDown: { enabled: true, type: 'wol', mac: 'AA:BB:CC:DD:EE:FF' } } }, 'thumbsDown')).toBe(true);
  });

  it('still shows a Wake-on-LAN entry whose address can never fire', () => {
    // Five octets: the agent cannot send a magic packet to it, but it sits on
    // the key and must stay visible and reachable to be switched off
    // (2026-10-27). The warning says it never fires.
    const broken = { thumb: { enabled: true, type: 'wol', mac: 'AA:BB:CC:DD:EE' } };
    expect(webhookConfigured(broken.thumb)).toBe(false);
    expect(webhookOnKey(broken, 'thumbsUp')).toBe(true);
    expect(keyMapTarget(broken, 'thumbsUp')).toBe('thumb');
    expect(groupKeyWebhookWarnKey(broken, 'thumbsUp')).toBe('multiroom.groupKeysWebhookWarnSharedUnused');
  });
});

describe('validWolMac', () => {
  it('takes the forms the agent parses and nothing shorter or longer', () => {
    for (const ok of ['AA:BB:CC:DD:EE:FF', 'aa-bb-cc-dd-ee-ff', ' AA:BB:CC:DD:EE:FF ', 'aabb.ccdd.eeff']) {
      expect(validWolMac(ok), ok).toBe(true);
    }
    for (const bad of ['', 'AA:BB:CC:DD:EE', 'AA:BB:CC:DD:EE:FF:00:11', 'AA:BB-CC:DD:EE:FF', 'not a mac']) {
      expect(validWolMac(bad), bad).toBe(false);
    }
  });
});

describe('the shared thumbs entry', () => {
  const shared = { thumb: { enabled: true, url: 'http://x' }, buttons: {} };
  it('tells a per-key trigger from the shared one', () => {
    expect(webhookSourceOnKey(shared, 'thumbsUp')).toBe('thumb');
    expect(webhookSourceOnKey({ buttons: { thumbsUp: { enabled: true, url: 'http://y' } } }, 'thumbsUp')).toBe('key');
    expect(webhookSourceOnKey({}, 'thumbsUp')).toBe('');
  });
  it('opens the shared entry from a thumbs key it alone lights', () => {
    expect(keyMapTarget(shared, 'thumbsUp')).toBe('thumb');
    expect(keyMapTarget(shared, 'thumbsDown')).toBe('thumb');
    expect(keyMapTarget(shared, 'prev')).toBe('prev');
    const both = { ...shared, buttons: { thumbsUp: { enabled: true, url: 'http://y' } } };
    expect(keyMapTarget(both, 'thumbsUp')).toBe('thumbsUp');
  });
  it('warns with the sentence that names the shared entry', () => {
    expect(groupKeyWebhookWarnKey(shared, 'thumbsUp')).toBe('multiroom.groupKeysWebhookWarnShared');
    expect(groupKeyWebhookWarnKey({ buttons: { thumbsUp: { enabled: true, url: 'http://y' } } }, 'thumbsUp')).toBe('multiroom.groupKeysWebhookWarn');
  });
  it('only says the shared entry fires on the other key when it really does', () => {
    expect(sharedThumbFiresOn(shared, 'thumbsDown', {})).toBe(true);
    // The other key carries a group, a key action, or its own webhook: the
    // agent never falls back to the shared entry there.
    const bindings = { thumbsUp: 'All', thumbsDown: 'Bath' };
    expect(groupKeyWebhookWarnKey(shared, 'thumbsUp', { bindings })).toBe('multiroom.groupKeysWebhookWarnSharedUnused');
    expect(groupKeyWebhookWarnKey(shared, 'thumbsUp', { bindings: { thumbsUp: 'All' }, keyActionOn: (k) => k === 'thumbsDown' }))
      .toBe('multiroom.groupKeysWebhookWarnSharedUnused');
    const own = { ...shared, buttons: { thumbsDown: { enabled: true, url: 'http://z' } } };
    expect(groupKeyWebhookWarnKey(own, 'thumbsUp', { bindings: { thumbsUp: 'All' } })).toBe('multiroom.groupKeysWebhookWarnSharedUnused');
    expect(groupKeyWebhookWarnKey(shared, 'thumbsUp', { bindings: { thumbsUp: 'All' } })).toBe('multiroom.groupKeysWebhookWarnShared');
  });
});

describe('groupKeyErrorBannerKey', () => {
  it('turns the kinds the user can act on into their own sentence', () => {
    expect(groupKeyErrorBannerKey('master-unresponsive')).toBe('speaker.groupKeyErrorUnresponsive');
    expect(groupKeyErrorBannerKey('member-unresolved')).toBe('speaker.groupKeyErrorMoved');
    expect(groupKeyErrorBannerKey('form-refused')).toBe('speaker.groupKeyErrorBanner');
    expect(groupKeyErrorBannerKey(undefined)).toBe('speaker.groupKeyErrorBanner');
  });
});

// Every string the group keys section and the key map marker can show must
// exist in all bundles and must not be left in English in a non-English one.
describe('group keys i18n', () => {
  const bundles = ['en', 'de', 'fr', 'es', 'nl', 'pl', 'cs', 'tr', 'uk', 'lt', 'lv', 'ar', 'ja', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];
  const read = (loc) => JSON.parse(
    readFileSync(new URL(`./i18n/bundles/${loc}.json`, import.meta.url), 'utf8'));
  const en = read('en');
  const keys = Object.keys(en).filter((k) => k.startsWith('multiroom.groupKeys') || k.startsWith('settingsView.webhookGroupKey')
    || k.startsWith('speaker.groupKeyError') || k === 'settingsView.webhookRemoteLegendGroup'
    || k === 'settingsView.webhookThumbSharedNote' || k === 'settingsView.webhookMacInvalid');
  it('has the section strings in English at all', () => {
    expect(keys.length).toBeGreaterThanOrEqual(20);
  });
  it('is present and translated in every bundle, placeholders intact', () => {
    const ph = (s) => (String(s).match(/\{\{\s*\w+\s*\}\}/g) || []).sort().join('|');
    for (const loc of bundles.filter((l) => l !== 'en')) {
      const b = read(loc);
      for (const k of keys) {
        expect(b[k], `${loc}.json ${k}`).toBeTruthy();
        expect(b[k], `${loc}.json ${k} untranslated`).not.toBe(en[k]);
        expect(ph(b[k]), `${loc}.json ${k} placeholders`).toBe(ph(en[k]));
      }
    }
  });
});

describe('groupKeyErrorBanners', () => {
  const label = (b) => b.name;
  it('gives each kind its own sentence and keeps every reason', () => {
    const out = groupKeyErrorBanners([
      { name: 'A', groupKeyError: 'resolve: moved', groupKeyErrorKind: 'member-unresolved' },
      { name: 'B', groupKeyError: 'form: setZone: boom', groupKeyErrorKind: 'form-refused' },
      { name: 'C', groupKeyError: 'resolve: gone', groupKeyErrorKind: 'member-unresolved' },
    ], label);
    expect(out).toEqual([
      { key: 'speaker.groupKeyErrorMoved', names: 'A, C', reason: 'resolve: moved', reasons: ['resolve: moved', 'resolve: gone'] },
      { key: 'speaker.groupKeyErrorBanner', names: 'B', reason: 'form: setZone: boom', reasons: ['form: setZone: boom'] },
    ]);
  });
  it('gives each generic refusal its own line, since the reason is in the sentence', () => {
    const out = groupKeyErrorBanners([
      { name: 'A', groupKeyError: 'x' }, { name: 'B', groupKeyError: 'y' },
    ], label);
    expect(out.map(o => o.names)).toEqual(['A', 'B']);
  });
});

// shell2/speakers/keywebhook.js: the pure half of the key editor's Webhook tab
// (keyeditor.js draws it). A preset key of the speaker can send a web request
// when it is pressed, for example to Home Assistant; the speaker agent keeps
// the request in its webhook document (GET / PUT /api/webhooks,
// internal/webhooks in the agent):
//
//   { thumb: {...}, buttons: { preset1..preset6, aux, power, prev, next,
//     playPause, thumbsUp, thumbsDown: { enabled, type, method, url, body,
//     content_type, mode, note, ... } } }
//
// The agent knows a webhook on the six keys of the first row only: a key
// pressed twice (the second row) reaches it as a preset recall of its own and
// has no entry. The tab edits one key's entry; every save is a read of the
// whole document, this one entry changed, and the whole document written back
// (withKeyWebhook), so the other keys, the shared thumbs entry and anything an
// integration such as Home Assistant put there stay as they were.
//
// Data in, data out: no DOM and no api.js, so vitest reads it as it is.

import { ROW_SIZE } from '../../presetrows.js';
import { webhookPresent } from '../../groupkeys.js';
import { sanitizeWebhookNote } from '../../webhooknote.js';

// webhookKeyId is the agent's id of a key's entry ('preset3'), '' for a key
// that has none (the second row).
export function webhookKeyId(slot) {
  const s = Number(slot);
  return Number.isInteger(s) && s >= 1 && s <= ROW_SIZE ? `preset${s}` : '';
}

// defaultWebhookBody is the body a new request starts with: the key and the
// speaker it was pressed on, the same document the Home Assistant integration
// sends, so a hub can tell the presses apart.
export function defaultWebhookBody(slot, deviceID) {
  const key = webhookKeyId(slot);
  return key ? JSON.stringify({ key, speaker: String(deviceID || '') }) : '';
}

const isObj = (v) => !!v && typeof v === 'object' && !Array.isArray(v);

// normalizeWebhooks turns what the agent answered (or nothing) into a document
// the tab can edit, keeping every field it does not know.
export function normalizeWebhooks(raw) {
  const doc = isObj(raw) ? raw : {};
  return { ...doc, thumb: isObj(doc.thumb) ? { ...doc.thumb } : {}, buttons: isObj(doc.buttons) ? { ...doc.buttons } : {} };
}

// keyWebhookEntry is the key's entry in the document, or null.
export function keyWebhookEntry(cfg, slot) {
  const id = webhookKeyId(slot);
  const a = id && cfg && isObj(cfg.buttons) ? cfg.buttons[id] : null;
  return isObj(a) ? a : null;
}

// keyWebhookOn reports whether the key sends a request when pressed: switched
// on and filled in (groupkeys.js webhookPresent, the remote key map's test).
export function keyWebhookOn(cfg, slot) {
  return webhookPresent(keyWebhookEntry(cfg, slot));
}

// keyWebhookSlots is the keys that carry a webhook, for the badges on the keys.
export function keyWebhookSlots(cfg) {
  const out = [];
  for (let s = 1; s <= ROW_SIZE; s++) if (keyWebhookOn(cfg, s)) out.push(s);
  return out;
}

// keyWebhookKind is the transport of the key's entry when it is not a web
// request ('wol', 'udp'), '' otherwise. Those are edited in the remote key
// map, which knows their fields; the tab says so instead of offering a form
// that would turn them into a web request.
export function keyWebhookKind(cfg, slot) {
  const a = keyWebhookEntry(cfg, slot);
  const ty = a ? String(a.type || '') : '';
  return ty === 'wol' || ty === 'udp' ? ty : '';
}

// webhookDraft is what the form shows for the key: its entry, or a new
// request (switched off, POST, the default body) when it has none.
export function webhookDraft(cfg, slot, deviceID) {
  const a = keyWebhookEntry(cfg, slot);
  const fresh = !a || (!a.url && !a.body);
  const method = fresh ? 'POST' : String(a.method || 'GET').toUpperCase();
  return {
    enabled: !!a && a.enabled === true,
    url: (a && a.url) ? String(a.url) : '',
    method,
    body: (a && a.body) ? String(a.body) : defaultWebhookBody(slot, deviceID),
    mode: a && a.mode === 'replace' ? 'replace' : 'additional',
    note: (a && a.note) ? String(a.note) : '',
  };
}

// webhookDraftError is the i18n key (under ui2.speakers.keyEditor) of what
// keeps the draft from being saved or tested, '' when nothing does. A request
// switched off may be saved without an address.
export function webhookDraftError(draft, { test = false } = {}) {
  const d = draft || {};
  const url = String(d.url || '').trim();
  if (!url) return d.enabled || test ? 'whUrlRequired' : '';
  if (!/^https?:\/\/[^\s/]+/i.test(url)) return 'whUrlScheme';
  return '';
}

// webhookAction is the request the draft describes, as the agent stores and
// tests it. A GET sends no body, so none is kept. The note always goes along,
// also empty: the agent keeps an entry's note when a write leaves the field
// out, so clearing it has to be said.
export function webhookAction(draft, prev = null) {
  const d = draft || {};
  const method = String(d.method || 'GET').toUpperCase();
  const body = method === 'GET' ? '' : String(d.body || '').trim();
  const p = isObj(prev) && (!prev.type || prev.type === 'http') ? prev : {};
  return {
    enabled: d.enabled === true,
    type: 'http',
    method,
    url: String(d.url || '').trim(),
    body,
    content_type: body ? String(p.content_type || '') : '',
    note: sanitizeWebhookNote(d.note),
  };
}

// withKeyWebhook is cfg with the key's entry replaced by the draft, every
// other entry (the other keys, the shared thumbs entry, fields the app does
// not know) carried over untouched. A draft switched off with no address
// takes the entry away: there is nothing left on the key to keep. cfg itself
// is not changed.
export function withKeyWebhook(cfg, slot, draft) {
  const doc = normalizeWebhooks(cfg);
  const id = webhookKeyId(slot);
  if (!id) return doc;
  const prev = keyWebhookEntry(doc, slot);
  const a = webhookAction(draft, prev);
  if (!a.enabled && !a.url) {
    delete doc.buttons[id];
    return doc;
  }
  // Fields of the entry the form does not show (an integration's own) stay.
  const keep = prev && (!prev.type || prev.type === 'http') ? prev : {};
  doc.buttons[id] = { ...keep, ...a, mode: draft && draft.mode === 'replace' ? 'replace' : 'additional' };
  return doc;
}

// sameKeyWebhook reports whether two documents hold the same entry for the
// key, the read-back's test after a save.
export function sameKeyWebhook(a, b, slot) {
  const x = keyWebhookEntry(a, slot);
  const y = keyWebhookEntry(b, slot);
  if (!x || !y) return !x && !y;
  const pick = (e) => [e.enabled === true, String(e.type || 'http'), String(e.method || 'GET').toUpperCase(),
    String(e.url || ''), String(e.body || ''), e.mode === 'replace' ? 'replace' : 'additional'];
  return JSON.stringify(pick(x)) === JSON.stringify(pick(y));
}

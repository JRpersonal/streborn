// webhooknote.js: what a key's webhook does, in words. Every webhook entry
// on the speaker (agent internal/webhooks, GET / PUT /api/webhooks) can carry
// a note the user wrote ("Turns the living-room lamp on via Home Assistant").
// With several keys bound, the URLs alone said little; the overview under the
// remote key map lists each key with its note, or, without one, a description
// made from the entry itself.
//
// Data in, data out: no DOM and no api.js, so vitest reads it as it is.

import { webhookPresent } from './groupkeys.js';

// NOTE_MAX is the longest note the agent keeps, in characters
// (webhooks.NoteMaxRunes).
export const NOTE_MAX = 120;

// sanitizeWebhookNote is the agent's SanitizeNote, so what the form keeps is
// what the speaker answers: one line of plain text, control characters as
// spaces, no angle brackets, no invisible format characters, runs of white
// space as one, trimmed, at most NOTE_MAX characters.
export function sanitizeWebhookNote(s) {
  const str = String(s == null ? '' : s);
  let out = '';
  let n = 0;
  let space = false;
  for (const ch of str) {
    if (ch === '<' || ch === '>') continue;
    // Format characters first: JS counts U+FEFF as white space, Go does not.
    if (/\p{Cf}/u.test(ch)) continue;
    if (/[\s\p{Cc}]/u.test(ch)) { space = true; continue; }
    if (space && n > 0) {
      if (n + 1 >= NOTE_MAX) break;
      out += ' ';
      n++;
    }
    space = false;
    if (n >= NOTE_MAX) break;
    out += ch;
    n++;
  }
  return out;
}

// isStrIntegrationHook reports whether an http entry is the Home Assistant
// integration's binding: Home Assistant's webhook path (/api/webhook/<id>)
// and a body that names the key, the document the integration sends.
export function isStrIntegrationHook(a) {
  if (!a || (a.type && a.type !== 'http')) return false;
  let path = '';
  try { path = new URL(String(a.url || '').trim()).pathname; } catch { return false; }
  if (!/^\/api\/webhook\/[^/]+\/?$/.test(path)) return false;
  try {
    const b = JSON.parse(String(a.body || ''));
    return !!b && typeof b === 'object' && !Array.isArray(b) && 'key' in b;
  } catch { return false; }
}

// webhookAutoDescription says what an entry does when the user wrote no note:
// the Home Assistant integration's binding by name, a Wake-on-LAN or UDP
// packet by its target, any other request by the host it goes to.
export function webhookAutoDescription(a, t) {
  const e = a && typeof a === 'object' ? a : {};
  if (e.type === 'wol') return `${t('settingsView.webhookTypeWol')} ${String(e.mac || '').trim()}`.trim();
  if (e.type === 'udp') return `${t('settingsView.webhookTypeUdp')} ${e.host || ''}${e.port ? ':' + e.port : ''}`.trim();
  if (isStrIntegrationHook(e)) return t('settingsView.webhookAutoHa');
  const url = String(e.url || '').trim();
  try { return new URL(url).host || url; } catch { return url; }
}

// webhookSummary is the line the overview shows for an entry: the user's
// note when there is one (auto false), else the automatic description.
export function webhookSummary(a, t) {
  const note = sanitizeWebhookNote(a && a.note);
  return note ? { text: note, auto: false } : { text: webhookAutoDescription(a, t), auto: true };
}

// The keys in the order the remote shows them, top to bottom, then the shared
// thumbs entry. label is the i18n key (or a fixed name) the overview uses.
const OVERVIEW_KEYS = [
  ['power', 'Power'], ['aux', 'AUX'],
  ['preset1', 1], ['preset2', 2], ['preset3', 3], ['preset4', 4], ['preset5', 5], ['preset6', 6],
  ['playPause', 'settingsView.webhookKeyPlayPause'], ['prev', 'settingsView.webhookKeyPrev'],
  ['next', 'settingsView.webhookKeyNext'], ['thumbsDown', 'settingsView.webhookKeyThumbsDown'],
  ['thumbsUp', 'settingsView.webhookKeyThumbsUp'],
];

function keyLabelOf(label, t) {
  if (typeof label === 'number') return t('preset.key', { n: label });
  return label.startsWith('settingsView.') ? t(label) : label;
}

// webhookOverview lists every key of the document that sends something when
// pressed (switched on and filled in, webhookPresent), in remote order, with
// its label and summary: [{ id, label, text, auto }]. The shared thumbs entry
// comes last under its own id 'thumb'.
export function webhookOverview(cfg, t) {
  const c = cfg && typeof cfg === 'object' ? cfg : {};
  const buttons = c.buttons && typeof c.buttons === 'object' ? c.buttons : {};
  const out = [];
  for (const [id, label] of OVERVIEW_KEYS) {
    const a = buttons[id];
    if (!webhookPresent(a)) continue;
    out.push({ id, label: keyLabelOf(label, t), ...webhookSummary(a, t) });
  }
  if (webhookPresent(c.thumb)) out.push({ id: 'thumb', label: t('settingsView.webhookKeyThumb'), ...webhookSummary(c.thumb, t) });
  return out;
}

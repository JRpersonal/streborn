// What one speaker needs from you (UI 2.0 phase 5, attention.js): the lists
// main.js builds for the classic wedge and issue banners become one item list
// per speaker, worded with the classic banner's sentence for that speaker
// alone, with the same buttons, as a chip, a list-card note and an Overview
// card that names the speaker.
import { describe, it, expect, vi, afterEach } from 'vitest';
import { setLocale, t } from '../i18n/index.js';
import { escapeHtml } from '../utils.js';
import { state } from '../state.js';
import {
  ATTENTION_KINDS, attentionCardHTML, attentionChip, attentionItems, attentionNoteHTML, itemActions, itemText,
  runAttentionAction, setSpeakerAttentionRunner, speakerAttention, speakerIssuesFrom,
} from './attention.js';
import { restarts } from '../restartwait.js';

setLocale('en');
afterEach(() => { state.speakerIssues = undefined; setSpeakerAttentionRunner(null); });

const kitchen = { host: '192.0.2.10', friendlyName: 'Kitchen', conflictingMod: 'AfterTouch' };
const bath = { host: '192.0.2.11', friendlyName: 'Bath', foreignCloudURL: 'http://cloud.example' };
const label = (b) => b.friendlyName;

describe('speakerIssuesFrom', () => {
  it('splits the banner lists into one ordered item list per speaker', () => {
    const issues = speakerIssuesFrom({
      wedged: [bath], conflict: [kitchen], foreignCloud: [bath], weakWifi: [kitchen],
    }, label);
    expect(Object.keys(issues).sort()).toEqual([bath.host, kitchen.host].sort());
    expect(issues[kitchen.host].map((i) => i.kind)).toEqual(['conflict', 'weakWifi']);
    expect(issues[bath.host].map((i) => i.kind)).toEqual(['wedged', 'foreignCloud']);
    expect(issues[kitchen.host][0]).toMatchObject({ name: 'Kitchen', mod: 'AfterTouch' });
    expect(issues[bath.host][1]).toMatchObject({ url: 'http://cloud.example' });
  });

  it('knows every classic banner kind', () => {
    expect(ATTENTION_KINDS).toEqual(['fwDead', 'wedged', 'fault', 'noNet', 'conflict', 'foreignCloud', 'storm',
      'keyErr', 'holdErr', 'staleKey', 'weakWifi', 'badName']);
  });

  // The agent reports the slot; the sentence names the key (#3042).
  it('names the key of a lost folder and of a refused hold, slot 11 as key 5 pressed twice', () => {
    const b = { ...kitchen, staleFolderKeySlot: '11', holdRefusedSource: 'SPOTIFY', holdRefusedSlot: '11' };
    const items = speakerIssuesFrom({ staleKey: [b], holdErr: [b] }, label)[kitchen.host];
    expect(items.map((i) => i.slot)).toEqual(['11', '11']);
    for (const i of items) {
      expect(itemText(i).text).toContain('key 5 (twice)');
      expect(itemText(i).text).not.toMatch(/\b11\b/);
    }
    expect(itemText({ kind: 'holdErr', source: 'UPNP', name: 'Kitchen', slot: '?' }).text).toContain('key ?');
  });

  // A refused long press is over and nothing is left to do: it can be put
  // away. Another key, or another source, is a new message (#1587).
  it('offers to dismiss a refused long press, each refusal on its own', () => {
    const of = (slot, source) => speakerIssuesFrom({ holdErr: [{ ...kitchen, holdRefusedSource: source, holdRefusedSlot: slot }] }, label)[kitchen.host][0];
    const acts = itemActions(of('3', 'LOCAL_INTERNET_RADIO'));
    expect(acts).toEqual([{ act: 'dismiss', label: t('speaker.issueDismiss'), dismiss: 'hold-3-LOCAL_INTERNET_RADIO' }]);
    expect(itemActions(of('2', 'LOCAL_INTERNET_RADIO'))[0].dismiss).not.toBe(acts[0].dismiss);
    expect(itemActions(of('3', 'SPOTIFY'))[0].dismiss).not.toBe(acts[0].dismiss);
  });

  it('names the key that already holds the station, in the tooltip too', () => {
    const b = { ...kitchen, holdRefusedSource: 'LOCAL_INTERNET_RADIO', holdRefusedSlot: '3', holdRefusedOnKey: '7' };
    const issues = speakerIssuesFrom({ holdErr: [b] }, label);
    expect(speakerAttention(kitchen.host, issues).why).toMatch(/key 3 .*This station is already on key 1 \(twice\)\.$/);
  });

  it('hands the sidebar the reason in the words of the card', () => {
    const issues = speakerIssuesFrom({ noNet: [kitchen], holdErr: [{ ...kitchen, holdRefusedSource: 'UPNP', holdRefusedSlot: '3' }] }, label);
    const { why, items } = speakerAttention(kitchen.host, issues);
    const words = items.map(itemText);
    expect(why).toBe(`${words[0].title} ${words[0].text}\n${words[1].text}`);
    expect(why).toContain('key 3');
    expect(speakerAttention(bath.host, issues).why).toBe('');
  });

  // The speaker's own Bose software stopped answering (boxHealth
  // firmware-unresponsive): unplug it, or for a Portable, whose battery stays
  // in, restart it with AUX on the charger. It blocks playing, so danger.
  it('says Bose software that stopped answering on that speaker, with the Portable\'s own restart', () => {
    const st30 = { host: '192.0.2.20', friendlyName: 'Living room', model: 'SoundTouch 30' };
    const portable = { host: '192.0.2.21', friendlyName: 'Garden', model: 'SoundTouch Portable' };
    const issues = speakerIssuesFrom({ fwDead: [st30, portable] }, label);
    expect(issues[st30.host].map((i) => i.kind)).toEqual(['fwDead']);
    expect(attentionChip(issues[st30.host]).kind).toBe('danger');
    const html = attentionCardHTML(issues[st30.host], 'Living room');
    expect(html).toContain(t('speaker.fwDeadTitle'));
    expect(html).toContain(escapeHtml(t('speaker.fwDeadBanner', { name: 'Living room' })));
    const pHtml = attentionNoteHTML(issues[portable.host]);
    expect(pHtml).toContain(escapeHtml(t('speaker.fwDeadBannerPortable', { name: 'Garden' })));
    expect(pHtml).not.toContain(escapeHtml(t('speaker.fwDeadBanner', { name: 'Garden' })));
    expect(itemActions({ kind: 'fwDead' })).toEqual([]);
  });

  // A fault of the speaker itself its agent is certain of (speakerfaults.js):
  // a Portable whose battery no longer answers can stay silent while the
  // display works. It blocks playing, so danger; no buttons, the sentence
  // says what to try. A code this app does not know is not shown at all.
  it('says a battery that does not answer on that speaker, in the danger colour', () => {
    const garden = { host: '192.0.2.22', friendlyName: 'Garden', model: 'SoundTouch Portable', speakerFaults: 'battery-no-answer,some-future-fault' };
    const issues = speakerIssuesFrom({ fault: [garden], weakWifi: [garden] }, label);
    expect(issues[garden.host].map((i) => i.kind)).toEqual(['fault', 'weakWifi']);
    expect(issues[garden.host][0]).toMatchObject({ kind: 'fault', code: 'battery-no-answer', name: 'Garden' });
    expect(attentionChip(issues[garden.host]).kind).toBe('danger');
    const html = attentionCardHTML(issues[garden.host], 'Garden');
    expect(html).toContain(escapeHtml(t('speaker.faultBatteryTitle', { name: 'Garden' })));
    expect(html).toContain(escapeHtml(t('speaker.faultBatteryText')));
    expect(html).toContain('data-kind="fault"');
    expect(html).not.toContain('some-future-fault');
    expect(itemActions(issues[garden.host][0])).toEqual([]);
    // Only a code this app does not know: nothing at all.
    const odd = { host: '192.0.2.23', friendlyName: 'Odd', speakerFaults: 'some-future-fault' };
    expect(speakerIssuesFrom({ fault: [odd] }, label)).toEqual({});
  });

  // A speaker in a group that keeps losing the group's sound (#2300): the
  // group plays on, so a notice in the warn colour, not an error. Beside a
  // fault that blocks playing, the chip takes the danger colour.
  it('says a follower that keeps losing the group\'s sound as a notice', () => {
    const wla = { host: '192.0.2.24', friendlyName: 'Hi-fi', model: 'Wireless Link Adapter', speakerFaults: 'group-audio-lost' };
    const issues = speakerIssuesFrom({ fault: [wla] }, label);
    expect(issues[wla.host]).toHaveLength(1);
    expect(issues[wla.host][0]).toMatchObject({ kind: 'fault', code: 'group-audio-lost', name: 'Hi-fi' });
    expect(attentionChip(issues[wla.host]).kind).toBe('warn');
    const note = attentionNoteHTML(issues[wla.host]);
    expect(note).toContain('spl-attn--warn');
    expect(note).toContain(escapeHtml(t('speaker.faultGroupAudioTitle', { name: 'Hi-fi' })));
    expect(note).toContain(escapeHtml(t('speaker.faultGroupAudioText')));
    expect(itemActions(issues[wla.host][0])).toEqual([]);
    const both = { ...wla, speakerFaults: 'group-audio-lost,battery-no-answer' };
    const two = speakerIssuesFrom({ fault: [both] }, label)[wla.host];
    expect(two.map((i) => i.code)).toEqual(['group-audio-lost', 'battery-no-answer']);
    expect(attentionChip(two).kind).toBe('danger');
  });

  // A speaker whose Bose software never finished starting (#2396): nothing
  // plays, so danger. A Portable gets its AUX restart, a speaker on a plug
  // the power cycle.
  it('says Bose software that did not finish starting, with the Portable\'s own advice', () => {
    const st10 = { host: '192.0.2.25', friendlyName: 'Kitchen', model: 'SoundTouch 10', speakerFaults: 'bose-not-started' };
    const garden = { host: '192.0.2.26', friendlyName: 'Garden', model: 'SoundTouch Portable', speakerFaults: 'bose-not-started' };
    const issues = speakerIssuesFrom({ fault: [st10, garden] }, label);
    expect(issues[st10.host][0]).toMatchObject({ kind: 'fault', code: 'bose-not-started', portable: false });
    expect(issues[garden.host][0]).toMatchObject({ kind: 'fault', code: 'bose-not-started', portable: true });
    expect(attentionChip(issues[st10.host]).kind).toBe('danger');
    const html = attentionCardHTML(issues[st10.host], 'Kitchen');
    expect(html).toContain(escapeHtml(t('speaker.faultBootTitle', { name: 'Kitchen' })));
    expect(html).toContain(escapeHtml(t('speaker.faultBootText')));
    const portableHTML = attentionCardHTML(issues[garden.host], 'Garden');
    expect(portableHTML).toContain(escapeHtml(t('speaker.faultBootTextPortable')));
    expect(portableHTML).not.toContain(escapeHtml(t('speaker.faultBootText')));
    expect(itemActions(issues[st10.host][0])).toEqual([]);
  });

  // A speaker without STR's copy of its Wi-Fi is not something the owner has
  // to act on: the app keeps the copy itself (wificopy.js) and only the
  // speaker's Network settings mention it, quietly (2026-11-15).
  it('has no attention item for a speaker without STR\'s Wi-Fi copy', () => {
    expect(ATTENTION_KINDS).not.toContain('noWifi');
    expect(speakerIssuesFrom({ noWifi: [kitchen] }, label)).toEqual({});
    expect(itemActions({ kind: 'noWifi' })).toEqual([]);
  });

  it('says a dropout on a weak Wi-Fi signal on that speaker, as a dismissible heads-up', () => {
    const issues = speakerIssuesFrom({ weakWifi: [kitchen] }, label);
    const items = issues[kitchen.host];
    expect(items.map((i) => i.kind)).toEqual(['weakWifi']);
    expect(attentionChip(items).kind).toBe('warn');
    const html = attentionNoteHTML(items);
    expect(html).toContain(escapeHtml(t('speaker.weakWifiDropoutBanner', { name: 'Kitchen' })));
    expect(itemActions(items[0])).toEqual([{ act: 'dismiss', label: t('speaker.issueDismiss'), dismiss: 'weakwifi' }]);
    expect(html).toContain('data-dismiss="weakwifi"');
  });

  it('is empty without issues', () => {
    expect(speakerIssuesFrom({}, label)).toEqual({});
    expect(attentionItems(kitchen.host, {})).toEqual([]);
    expect(attentionChip([])).toBe(null);
    expect(attentionNoteHTML([])).toBe('');
    expect(attentionCardHTML([], 'Kitchen')).toBe('');
  });
});

describe('words and buttons', () => {
  it('chips a speaker that cannot play as danger, a heads-up as warn', () => {
    const issues = speakerIssuesFrom({ wedged: [bath], weakWifi: [kitchen] }, label);
    expect(attentionChip(issues[bath.host])).toEqual({ kind: 'danger', label: t('ui2.attention.chip') });
    expect(attentionChip(issues[kitchen.host]).kind).toBe('warn');
  });

  it('notes the classic sentence for this one speaker, with its buttons and dismiss kind', () => {
    const issues = speakerIssuesFrom({ conflict: [kitchen], weakWifi: [kitchen] }, label);
    const html = attentionNoteHTML(issues[kitchen.host]);
    expect(html).toContain(escapeHtml(t('speaker.conflictModBanner', { name: 'Kitchen', mod: 'AfterTouch' })));
    expect(html).toContain(escapeHtml(t('speaker.weakWifiDropoutBanner', { name: 'Kitchen' })));
    expect(html).toContain('data-attn="removeConflict"');
    expect(html).toContain('data-dismiss="conflict"');
    expect(html).toContain('data-dismiss="weakwifi"');
    expect(html).toContain(`data-host="${kitchen.host}"`);
    expect(html).toContain(t('speaker.conflictRemoveBtn'));
    expect(html).toContain(t('speaker.issueDismiss'));
  });

  it('offers Put STR back for a foreign cloud address, and the restart for a storm', () => {
    expect(itemActions({ kind: 'foreignCloud' }).map((a) => a.act)).toEqual(['cloudRestore']);
    expect(itemActions({ kind: 'foreignCloud' })[0].label).toBe('Put STR back');
    expect(itemActions({ kind: 'storm' }).map((a) => a.act)).toEqual(['stormRestart']);
    expect(itemActions({ kind: 'wedged' })).toEqual([]);
  });

  it('keeps the storm restart off and says Restarting while a restart runs (#1768)', () => {
    const host = '192.0.2.77';
    restarts.requested(host);
    const [a] = itemActions({ kind: 'storm', host });
    expect(a.disabled).toBe(true);
    expect(a.label).toBe(t('speaker.restartingBtn'));
    const html = attentionNoteHTML([{ kind: 'storm', host, name: 'Kitchen' }]);
    expect(html).toMatch(/data-attn="stormRestart"[^>]* disabled>/);
    expect(itemActions({ kind: 'storm', host: '192.0.2.78' })[0].disabled).toBeUndefined();
  });

  it('heads the Overview card with the speaker\'s name', () => {
    const issues = speakerIssuesFrom({ wedged: [bath] }, label);
    const html = attentionCardHTML(issues[bath.host], 'Bath');
    expect(html).toContain(t('ui2.attention.heading', { name: 'Bath' }));
    expect(html).toContain('Bath needs your attention');
    expect(html).toContain(t('speaker.wedgedTitle'));
    expect(html).toContain(escapeHtml(t('speaker.wedgedBanner', { name: 'Bath' })));
    expect(html).toContain('sps-attn--danger');
  });

  it('escapes what a speaker reports', () => {
    const bad = { host: '192.0.2.12', friendlyName: '<b>x</b>', foreignCloudURL: '"><img>' };
    const html = attentionNoteHTML(speakerIssuesFrom({ foreignCloud: [bad] }, label)[bad.host]);
    expect(html).not.toContain('<b>x</b>');
    expect(html).not.toContain('"><img>');
  });

  it('reads state.speakerIssues for the sidebar', () => {
    state.speakerIssues = speakerIssuesFrom({ storm: [kitchen] }, label);
    const a = speakerAttention(kitchen.host);
    expect(a.items).toHaveLength(1);
    expect(a.chip.kind).toBe('danger');
    expect(speakerAttention(bath.host)).toEqual({ items: [], chip: null, why: '' });
  });
});

describe('runAttentionAction', () => {
  it('hands a button press to the runner main.js registered', () => {
    const run = vi.fn();
    setSpeakerAttentionRunner(run);
    const btn = { dataset: { host: kitchen.host, attn: 'dismiss', dismiss: 'weakwifi' }, disabled: false, getAttribute: () => null };
    const target = { closest: (sel) => (sel === '.attn-act' ? btn : null) };
    expect(runAttentionAction(target)).toBe(true);
    expect(run).toHaveBeenCalledWith(kitchen.host, 'dismiss', btn, 'weakwifi');
    expect(runAttentionAction({ closest: () => null })).toBe(false);
  });
});

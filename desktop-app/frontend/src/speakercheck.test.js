import { describe, it, expect, vi } from 'vitest';
import { readdirSync, readFileSync } from 'node:fs';
import {
  CHECK_VERDICTS, CHECK_STEP_KEYS, MAX_CHECKS, allowsInstallAgain, checkLeadText, checkMailSection,
  checkResultHTML, checkSteps, checkTargets, failingSpeakers, isPortableSpeaker, needsAttention, precheckHTML,
  runSpeakerChecks, speakerCheckKeys, supportMailBody,
} from './speakercheck.js';
import { encodeURIStrict } from './utils.js';
import { fileSource } from './test/source.js';

const dir = new URL('./i18n/bundles/', import.meta.url);
const bundles = Object.fromEntries(readdirSync(dir).filter((f) => f.endsWith('.json'))
  .map((f) => [f.replace(/\.json$/, ''), JSON.parse(readFileSync(new URL(f, dir), 'utf8'))]));
const en = bundles.en;
const tEn = (k, vars = {}) => String(en[k] || k).replace(/\{\{(\w+)\}\}/g, (_, v) => (v in vars ? vars[v] : ''));
const placeholders = (s) => [...String(s).matchAll(/\{\{(\w+)\}\}/g)].map((m) => m[1]).sort();

const res = (verdict, extra = {}) => ({ host: '192.0.2.20', verdict, pcNetworks: '192.0.2.0/24 on WLAN', summary: '', ...extra });

describe('speaker check strings', () => {
  const keys = speakerCheckKeys();

  it('has every key in all twenty-one languages with the English placeholders', () => {
    expect(Object.keys(bundles)).toHaveLength(21);
    for (const [code, b] of Object.entries(bundles)) {
      for (const k of keys) {
        expect(typeof b[k] === 'string' && b[k].trim().length > 0, `${code}: ${k}`).toBe(true);
        expect(placeholders(b[k]), `${code}: ${k}`).toEqual(placeholders(en[k]));
      }
    }
  });

  it('uses no dashes as punctuation and blames no Wi-Fi band or firewall', () => {
    for (const [code, b] of Object.entries(bundles)) {
      for (const k of [...keys, 'speaker.strNotRunningTooltip', 'ui2.speakers.list.strNotRunningNote']) {
        expect(b[k], `${code}: ${k}`).not.toMatch(/[–—]| - /);
        expect(b[k], `${code}: ${k}`).not.toMatch(/GHz|WPA/i);
      }
      for (const k of keys) expect(b[k], `${code}: ${k}`).not.toMatch(/firewall/i);
    }
  });

  it('no longer sends a not-answering speaker straight to the install', () => {
    expect(en['speaker.strNotRunningTooltip']).not.toMatch(/install/i);
    expect(en['ui2.speakers.list.strNotRunningNote']).not.toMatch(/setting up STR again/i);
    expect(bundles.de['speaker.strNotRunningTooltip']).not.toContain('installieren');
    // The old confirm body that went straight to the installation is gone.
    for (const b of Object.values(bundles)) expect(b['speaker.strNotRunningConfirmBody']).toBeUndefined();
  });

  it('points a speaker without Wi-Fi to the Bose app first, and writes German with du', () => {
    expect(en['speakerCheck.step.boseApp']).toContain('Add speaker');
    expect(en['speakerCheck.step.boseApp']).toContain('Bose SoundTouch app');
    expect(bundles.de['speakerCheck.step.boseApp']).toContain('deinem Handy');
    expect(bundles.de['speakerCheck.step.power']).toContain('weiß');
    expect(bundles.de['speakerCheck.beforeReport']).toContain('du');
  });
});

describe('verdict to steps', () => {
  it('knows the eight verdicts of the Go side', () => {
    expect(CHECK_VERDICTS).toEqual(['ok', 'str-silent', 'pc-offline', 'hung', 'restart-hung', 'other-network', 'off-network', 'no-answer']);
    // speakercheck.go must use the same words.
    const go = readFileSync(new URL('../../speakercheck.go', import.meta.url), 'utf8');
    for (const v of CHECK_VERDICTS) expect(go).toContain(`= "${v}"`);
    const frontendOnly = ['speakerCheck.lead.failed', 'speakerCheck.lead.stockBack'];
    for (const k of Object.values(speakerCheckKeys()).filter((x) => x.startsWith('speakerCheck.lead.') && !frontendOnly.includes(x))) {
      expect(go).toContain(`"${k}"`);
    }
  });

  it('walks an off-network speaker through power, a changed Wi-Fi, the Bose app, a new address and unplugging', () => {
    expect(checkSteps(res('off-network'))).toEqual(CHECK_STEP_KEYS['off-network']);
    expect(checkSteps(res('off-network'))).toEqual([
      'speakerCheck.step.power', 'speakerCheck.step.wifiChanged', 'speakerCheck.step.boseApp', 'speakerCheck.step.newAddress', 'speakerCheck.step.unplugLast',
    ]);
    // Ping could not run, or an address table entry is left over: the same
    // steps, without the "not even a ping" claim.
    expect(checkSteps(res('no-answer'))).toEqual(CHECK_STEP_KEYS['off-network']);
    expect(checkSteps(res('other-network')).slice(0, 2)).toEqual(['speakerCheck.step.wifiChanged', 'speakerCheck.step.sameWifi']);
    expect(checkSteps(res('hung'))[0]).toBe('speakerCheck.step.unplugFirst');
    expect(checkSteps(res('ok'))).toEqual([]);
    expect(checkSteps(null)).toEqual([]);
    expect(checkSteps(res('weird'))).toEqual([]);
  });

  it('asks about a changed Wi-Fi where nothing answers only, and never for a speaker on a cable', () => {
    const wifi = 'speakerCheck.step.wifiChanged';
    for (const v of CHECK_VERDICTS) {
      expect(checkSteps(res(v)).includes(wifi), v).toBe(['off-network', 'no-answer', 'other-network'].includes(v));
    }
    const box = { host: '192.0.2.20', lanAddrs: '192.0.2.20,192.0.2.21' };
    for (const v of ['off-network', 'no-answer', 'other-network']) {
      const steps = checkSteps(res(v), { ...box, wiredAddrs: '192.0.2.20' });
      expect(steps, v).toEqual(CHECK_STEP_KEYS[v].filter((k) => k !== wifi));
      expect(checkSteps(res(v), { ...box, wifiLink: 'wired' }), v).not.toContain(wifi);
      // The cable is the other address: this one is its Wi-Fi.
      expect(checkSteps(res(v), { ...box, wiredAddrs: '192.0.2.21' }), v).toContain(wifi);
      // The text says "as in the next step": the step with the Bose app has to follow.
      const all = checkSteps(res(v), box);
      expect(all[all.indexOf(wifi) + 1], v).toBe(v === 'other-network' ? 'speakerCheck.step.sameWifi' : 'speakerCheck.step.boseApp');
    }
  });

  it('keeps "install again" only for a speaker whose Bose firmware answers and STR does not', () => {
    expect(allowsInstallAgain(res('str-silent'))).toBe(true);
    for (const v of ['ok', 'pc-offline', 'hung', 'restart-hung', 'other-network', 'off-network', 'no-answer', '']) {
      expect(allowsInstallAgain(res(v)), v).toBe(false);
    }
    expect(allowsInstallAgain(null)).toBe(false);
    expect(allowsInstallAgain('busy')).toBe(false);
  });

  it('needs attention for a finding only, not for a speaker that answers or a check that could not run', () => {
    expect(needsAttention(res('ok'))).toBe(false);
    expect(needsAttention(res('off-network'))).toBe(true);
    expect(needsAttention(res('no-answer'))).toBe(true);
    // "The check found something you can probably fix yourself" would be an
    // overclaim for a check that found nothing.
    expect(needsAttention(res(''))).toBe(false);
    expect(needsAttention({ host: '192.0.2.20', verdict: '', error: 'boom' })).toBe(false);
    expect(needsAttention(null)).toBe(false);
  });

  it('restarts a Portable with AUX on its charger instead of unplugging it', () => {
    const portable = { host: '192.0.2.20', model: 'SoundTouch Portable' };
    const taigan = { host: '192.0.2.20', model: 'SoundTouch', variant: 'taigan' };
    expect(isPortableSpeaker(portable)).toBe(true);
    expect(isPortableSpeaker(taigan)).toBe(true);
    expect(isPortableSpeaker({ model: 'SoundTouch 10', variant: 'rhino' })).toBe(false);
    expect(isPortableSpeaker(null)).toBe(false);
    expect(checkSteps(res('hung'), portable)).toEqual(['speakerCheck.step.restartPortableFirst', 'speakerCheck.step.refreshAfter']);
    for (const v of ['off-network', 'no-answer', 'other-network']) {
      const steps = checkSteps(res(v), taigan);
      expect(steps, v).toContain('speakerCheck.step.restartPortableLast');
      expect(steps.some((k) => /unplug/.test(k)), v).toBe(false);
    }
    expect(en['speakerCheck.step.restartPortableFirst']).toContain('AUX');
    expect(en['speakerCheck.step.restartPortableFirst']).not.toMatch(/unplug/i);
    expect(checkSteps(res('hung'), { model: 'SoundTouch 20' })[0]).toBe('speakerCheck.step.unplugFirst');
  });

  it('sends a speaker that hangs since an install or update without power for a night, never into another install', () => {
    const r = res('restart-hung');
    expect(checkSteps(r)).toEqual(['speakerCheck.step.powerOffLong', 'speakerCheck.step.powerBackOn']);
    // A Portable keeps running on its battery: AUX, a long charge, and the battery only as
    // what helped another owner.
    expect(checkSteps(r, { model: 'SoundTouch Portable' })).toEqual([
      'speakerCheck.step.restartPortableFirst', 'speakerCheck.step.chargeLongPortable', 'speakerCheck.step.portableBatteryReport',
    ]);
    expect(needsAttention(r)).toBe(true);
    // Also for a Bose original STR was never seen on: the update journal knows better.
    expect(checkLeadText(r, { host: r.host, kind: 'stock', name: 'Kitchen' }, tEn)).toContain('since ST Reborn restarted it');
    for (const [k, words] of [['powerOffLong', 'über Nacht'], ['chargeLongPortable', 'über Nacht'], ['portableBatteryReport', 'nicht zum Herausnehmen'], ['powerBackOn', 'fünf Minuten']]) {
      expect(bundles.de['speakerCheck.step.' + k]).toContain(words);
    }
  });

  it('names a firewall or antivirus only when Go says no speaker answers this PC', () => {
    for (const v of ['hung', 'off-network', 'no-answer']) {
      expect(checkSteps(res(v, { pcMayBlock: true })), v).toEqual([...CHECK_STEP_KEYS[v], 'settingsView.errNoRoute']);
      expect(checkSteps(res(v)), v).not.toContain('settingsView.errNoRoute');
    }
    for (const [code, b] of Object.entries(bundles)) expect(b['settingsView.errNoRoute'], code).toBeTruthy();
    expect(en['settingsView.errNoRoute']).toContain('firewall or antivirus');
  });

  it('invites a Bose original STR was never on to its setup, without "again"', () => {
    const stock = { host: '192.0.2.20', kind: 'stock', offline: true };
    const gone = { host: '192.0.2.20', kind: 'stock', strNotRunning: true };
    expect(checkLeadText(res('str-silent'), 'Kitchen', tEn, stock)).toBe('Kitchen answers again. You can set it up now.');
    expect(checkSteps(res('str-silent'), stock)).toEqual([]);
    expect(checkResultHTML(res('str-silent'), 'Kitchen', tEn, stock)).not.toMatch(/again over your network|STR may still be starting/);
    expect(allowsInstallAgain(res('str-silent'))).toBe(true);
    // A speaker whose STR stopped keeps its own words and steps.
    expect(checkLeadText(res('str-silent'), 'Kitchen', tEn, gone)).toBe(tEn('speakerCheck.lead.strSilent', { name: 'Kitchen' }));
    expect(checkSteps(res('str-silent'), gone)).toEqual(CHECK_STEP_KEYS['str-silent']);
    // Every other verdict of an offline original reads as for any speaker.
    expect(checkSteps(res('off-network'), stock)).toEqual(CHECK_STEP_KEYS['off-network']);
  });

  it('words the lead with the name, the address and this computer\'s networks', () => {
    expect(checkLeadText(res('other-network'), 'Kitchen', tEn))
      .toBe('Kitchen has the address 192.0.2.20, which is in a different network than this computer (192.0.2.0/24 on WLAN). This computer cannot reach it there. That usually comes from a new or second router, a repeater or a guest Wi-Fi.');
    expect(checkLeadText(res('off-network'), 'Kitchen', tEn)).toBe('Nothing answers at 192.0.2.20, not even a ping. Kitchen is probably switched off or no longer on your Wi-Fi.');
    expect(checkLeadText(res('no-answer'), 'Kitchen', tEn)).toBe('Nothing answers at 192.0.2.20. Kitchen is probably switched off or no longer on your Wi-Fi.');
    for (const [code, b] of Object.entries(bundles)) expect(b['speakerCheck.lead.noAnswer'], code).not.toMatch(/ping/i);
    expect(checkLeadText({ host: '192.0.2.20', verdict: '', error: 'x' }, 'Kitchen', tEn)).toBe(en['speakerCheck.lead.failed']);
  });

  it('renders the lead and numbered steps, escaped', () => {
    const html = checkResultHTML(res('off-network'), 'Living <Room>', tEn);
    expect(html).toContain('Living &lt;Room&gt; is probably switched off');
    expect(html).toContain('<ol class="spk-check-steps">');
    expect((html.match(/<li>/g) || []).length).toBe(5);
    expect(checkResultHTML(res('ok'), 'Kitchen', tEn)).not.toContain('<ol');
  });
});

describe('who a report checks', () => {
  const A = { host: '192.0.2.1', friendlyName: 'A' };
  const OFF = { host: '192.0.2.2', friendlyName: 'Off', offline: true };
  const GONE = { host: '192.0.2.3', friendlyName: 'Gone', kind: 'stock', strNotRunning: true };
  const B = { host: '192.0.2.4', friendlyName: 'B' };

  it('picks the speakers the list shows as not answering', () => {
    expect(failingSpeakers([A, OFF, GONE, B, null])).toEqual([OFF, GONE]);
    expect(failingSpeakers(undefined)).toEqual([]);
  });

  it('checks the selected speaker first, then the failing ones, each once, capped', () => {
    expect(checkTargets(A, [A, OFF, GONE, B])).toEqual([A, OFF, GONE]);
    expect(checkTargets(OFF, [A, OFF, GONE])).toEqual([OFF, GONE]);
    expect(checkTargets(null, [A, B])).toEqual([]);
    const many = Array.from({ length: 9 }, (_, i) => ({ host: `192.0.2.${10 + i}`, offline: true }));
    expect(checkTargets(A, many)).toHaveLength(MAX_CHECKS);
  });

  it('runs each check once and survives a failing binding', async () => {
    const fn = vi.fn(async (host) => {
      if (host === OFF.host) throw new Error('boom');
      return res('off-network', { host });
    });
    const out = await runSpeakerChecks(fn, [GONE, OFF]);
    expect(fn).toHaveBeenCalledTimes(2);
    expect(out[0]).toEqual({ box: GONE, res: res('off-network', { host: GONE.host }) });
    expect(out[1].box).toBe(OFF);
    expect(out[1].res.verdict).toBe('');
    expect(out[1].res.error).toContain('boom');
  });

  it('lists what it found and carries one line per finding in the mail', () => {
    const found = [{ box: OFF, res: res('off-network') }];
    const html = precheckHTML(found, (b) => b.friendlyName, tEn);
    expect(html).toContain(en['speakerCheck.beforeReport']);
    expect(html).toContain('<b>Off</b>');
    const line = 'speaker check 192.0.2.2: off-network (22=silent 8090=silent; ping no, arp no)';
    const mail = checkMailSection([
      { box: A, res: res('ok', { host: A.host, summary: 'speaker check 192.0.2.1: ok (8888=open)' }) },
      { box: OFF, res: res('off-network', { host: OFF.host, summary: line }) },
      { box: GONE, res: { host: GONE.host, verdict: '', error: 'boom' } },
    ]);
    expect(mail).toContain('Speaker check (run before this mail)');
    expect(mail).toContain(line);
    expect(mail).toContain('speaker check 192.0.2.3: could not run: boom');
    // A healthy speaker is not in the mail.
    expect(mail).not.toContain('192.0.2.1');
    expect(checkMailSection([])).toBe('');
    expect(checkMailSection([{ box: A, res: res('ok') }])).toBe('');
  });

  it('keeps the support mailto short with every checked speaker failing', () => {
    // The longest line the Go side writes (other-network, every port, the
    // list streak and two of this PC's networks), MAX_CHECKS times.
    const summary = (i) => `speaker check 198.51.100.${200 + i}: other-network (22=silent 8090=silent 8091=silent 8888=silent 17008=silent; `
      + 'ping no, arp no, list: no answer for 59 min, this PC on 192.0.2.0/24 on WLAN, 203.0.113.0/24 on Ethernet)';
    const checks = Array.from({ length: MAX_CHECKS }, (_, i) => ({
      box: { host: `198.51.100.${200 + i}`, offline: true },
      res: res('other-network', { host: `198.51.100.${200 + i}`, summary: summary(i) }),
    }));
    const savePath = 'C:\\Users\\someone-with-a-long-name\\Downloads\\str-diagnostic-20261103-101010.zip';
    const body = supportMailBody(savePath, checks);
    expect(body).toContain(summary(0));
    expect(body).toContain('IMPORTANT: please attach that file');
    const url = 'mailto:support@example.com?subject=' + encodeURIStrict('ST Reborn support request') + '&body=' + encodeURIStrict(body);
    expect(url.length).toBeLessThan(1800);
    expect(supportMailBody(savePath, [])).not.toContain('Speaker check');
  });
});

describe('wiring', () => {
  it('runs the check from the classic list, the report link and the support mail', () => {
    const main = fileSource('main.js');
    // pickBox and checkSpeakerDialog left main.js for views/boxpicker.js.
    const picker = fileSource('views/boxpicker.js');
    // Awaited: pickBoxFromShell restores a running install's setup target
    // only after pickBox returns, so the dialog must be over by then.
    expect(picker).toContain('if (box.strNotRunning) { await checkSpeakerDialog(box); return; }');
    expect(picker).toContain('if (box.host) { await checkSpeakerDialog(box); return; }');
    expect(picker).not.toMatch(/[^t] checkSpeakerDialog\(box\); return;/);
    expect(main).not.toMatch(/[^t] checkSpeakerDialog\(box\); return;/);
    expect(picker).toContain('if (!installRunActive()) state.setupTarget = { kind: \'stock\', box: live };');
    expect(main).toContain("reportProblemWithCheck(`$" + "{repo}/issues`)");
    expect(main).toContain('checkSpeaker: CheckSpeaker,');
    expect(main).toContain('reportProblem: reportProblemWithCheck,');
    expect(main).not.toContain('speaker.strNotRunningConfirmBody');
    expect(picker).not.toContain('speaker.strNotRunningConfirmBody');
    const actions = fileSource('views/settings/actions.js');
    expect(actions).toContain('runSpeakerChecks(CheckSpeaker, checkTargets(box, state.boxes))');
    expect(actions).toContain("t('speakerCheck.mailAnyway')");
    expect(actions).toContain('supportMailBody(res.savePath, checks)');
    const help = fileSource('shell2/help/help.js');
    expect(help).toContain("data-report=\"1\"");
    expect(help).toContain('deps.reportProblem(btn.dataset.url)');
  });
});

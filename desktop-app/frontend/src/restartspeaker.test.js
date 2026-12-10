import { describe, it, expect, vi } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  restartPlanFor, restartConfirmBody, restartSpeaker, restartDoneText, restartAgentOnly,
  unplugNeeded, unplugText, restartPlansFor, splitByRestart, UNPLUG_HINT_MS,
} from './restartspeaker.js';
import { srcOf, srcContaining } from './test/source.js';

const here = dirname(fileURLToPath(import.meta.url));
const box = { host: '192.0.2.1', port: 8888 };
const t = (k, v) => (v && v.name ? `${k}(${v.name})` : k);
const missing = () => Object.assign(new Error('MISSING_BINDING: RestartSpeaker'), { code: 'MISSING_BINDING' });
const isMissingBinding = (e) => !!(e && e.code === 'MISSING_BINDING');

describe('restart speaker (chassis-aware)', () => {
  it('reads the plan, and says nothing it cannot know', async () => {
    expect(await restartPlanFor(box, { plan: async () => ({ mode: 'agent', battery: true }) }))
      .toEqual({ mode: 'agent', battery: true });
    expect(await restartPlanFor(box, { plan: async () => ({ mode: '' }) })).toBeNull();
    expect(await restartPlanFor(box, { plan: async () => { throw missing(); } })).toBeNull();
    expect(await restartPlanFor(box, { plan: async () => { throw new Error('timeout'); } })).toBeNull();
  });

  it('confirms with the hint on a speaker that only restarts ST Reborn', () => {
    expect(restartConfirmBody(t, { mode: 'agent' })).toBe('speaker.rebootAgentOnlyBody');
    expect(restartConfirmBody(t, { mode: 'agent', battery: true })).toBe('speaker.rebootAgentOnlyBodyBattery');
    expect(restartConfirmBody(t, { mode: 'speaker' })).toBe('speaker.rebootGenericBody');
    expect(restartConfirmBody(t, null)).toBe('speaker.rebootGenericBody');
  });

  it('uses the agent restart and never the old reboot when the binding is there', async () => {
    const reboot = vi.fn(async () => {});
    const res = await restartSpeaker(box, { restart: async () => ({ mode: 'agent' }), reboot, isMissingBinding });
    expect(res.mode).toBe('agent');
    expect(reboot).not.toHaveBeenCalled();
  });

  it('falls back to the full reboot only for a build without the binding', async () => {
    const reboot = vi.fn(async () => {});
    const res = await restartSpeaker(box, { restart: async () => { throw missing(); }, reboot, isMissingBinding });
    expect(reboot).toHaveBeenCalledWith('192.0.2.1', 8888);
    expect(res).toEqual({ mode: 'speaker', battery: false, fallback: true });

    const refused = new Error('the speaker is installing an update; try again once it is done');
    await expect(restartSpeaker(box, { restart: async () => { throw refused; }, reboot, isMissingBinding })).rejects.toBe(refused);
    expect(reboot).toHaveBeenCalledTimes(1);
  });

  it('tells the user when only ST Reborn restarted', () => {
    expect(restartAgentOnly({ mode: 'agent' })).toBe(true);
    expect(restartAgentOnly({ mode: 'speaker' })).toBe(false);
    expect(restartDoneText(t, { mode: 'speaker' }, 'Kitchen', 'full')).toBe('full');
    expect(restartDoneText(t, { mode: '' }, 'Kitchen', 'full')).toBe('full');
    expect(restartDoneText(t, { mode: 'agent' }, 'Kitchen', 'full')).toBe('speaker.restartingAgentOnlyToast(Kitchen)');
    expect(restartDoneText(t, { mode: 'agent', battery: true }, 'Kitchen', 'full')).toBe('speaker.restartingAgentOnlyToastBattery(Kitchen)');
  });

  it('has the hint in every bundle, naming ST Reborn, without dashes', () => {
    const dir = join(here, 'i18n', 'bundles');
    const files = readdirSync(dir).filter((f) => f.endsWith('.json'));
    expect(files.length).toBe(14);
    for (const f of files) {
      const b = JSON.parse(readFileSync(join(dir, f), 'utf8'));
      for (const k of ['speaker.rebootAgentOnlyBody', 'speaker.rebootAgentOnlyBodyBattery', 'speaker.restartingAgentOnlyToast', 'speaker.restartingAgentOnlyToastBattery']) {
        const v = b[k];
        expect(v, `${f}: ${k}`).toBeTruthy();
        expect(v, `${f}: ${k}`).toContain('ST Reborn');
        expect(v, `${f}: ${k} uses a dash`).not.toMatch(/[–—]| - /);
        if (k.includes('Toast')) expect(v, `${f}: ${k}`).toContain('{{name}}');
      }
    }
  });

  it('is what the Restart buttons call', () => {
    const actions = readFileSync(join(here, 'views', 'settings', 'actions.js'), 'utf8');
    const reboot = actions.slice(actions.indexOf("$('boxRebootBtn')"), actions.indexOf("$('boxRemoveConflictBtn')"));
    expect(reboot).toContain('restartSpeaker(box, restartDeps)');
    expect(reboot).toContain('restartConfirmBody(t, plan)');
    expect(reboot).not.toContain('await RebootBox(');
    for (const f of ['banners/speaker.js', 'banners/attention.js']) {
      const src = readFileSync(join(here, f), 'utf8');
      const storm = src.slice(src.indexOf('storm'));
      expect(storm, f).toContain('restartSpeaker(box, { restart: RestartSpeaker, reboot: RebootBox, isMissingBinding })');
    }
  });
});

// The flows that end in a restart (2026-12-10): on a speaker whose plan says
// ST Reborn alone, none of them restarts it by software; each says what waits
// for the restart and how the owner makes it.
describe('flows that end in a restart, on a speaker that must not reboot by software', () => {
  it('needs the owner only where the plan says ST Reborn alone', () => {
    expect(unplugNeeded({ mode: 'agent' })).toBe(true);
    expect(unplugNeeded({ mode: 'speaker' })).toBe(false);
    expect(unplugNeeded({ mode: '' })).toBe(false);
    expect(unplugNeeded(null)).toBe(false);
  });

  it('says what waits for the restart, then how to make it', () => {
    expect(unplugText(t, { mode: 'agent' }, 'Kitchen', 'speaker.badNameUnplugPending'))
      .toBe('speaker.badNameUnplugPending(Kitchen) speaker.unplugToFinish(Kitchen)');
    expect(unplugText(t, { mode: 'agent', battery: true }, 'Kitchen', ''))
      .toBe('speaker.unplugToFinishBattery(Kitchen)');
    expect(UNPLUG_HINT_MS).toBeGreaterThanOrEqual(15000);
  });

  it('asks every speaker at once and never throws', async () => {
    const plans = await restartPlansFor([box, { host: '192.0.2.2', port: 8888 }], {
      plan: async (host) => { if (host === '192.0.2.2') throw new Error('timeout'); return { mode: 'agent' }; },
    });
    expect(plans).toEqual([{ mode: 'agent' }, null]);
  });

  it('has the words in every bundle, without dashes', () => {
    const dir = join(here, 'i18n', 'bundles');
    const files = readdirSync(dir).filter((f) => f.endsWith('.json'));
    expect(files.length).toBe(14);
    const keys = ['speaker.unplugToFinish', 'speaker.unplugToFinishBattery', 'settingsView.restoreUnplugPending',
      'speaker.cloudRestoreUnplugPending', 'speaker.cloudRestoreUnplugNote', 'speaker.badNameUnplugPending',
      'settingsView.removeConflictUnplugPending', 'speaker.sshCloseUnplugPending', 'settingsView.foreignUnplugPending'];
    const named = ['speaker.unplugToFinish', 'speaker.unplugToFinishBattery', 'speaker.cloudRestoreUnplugPending', 'speaker.cloudRestoreUnplugNote', 'speaker.badNameUnplugPending'];
    for (const f of files) {
      const b = JSON.parse(readFileSync(join(dir, f), 'utf8'));
      for (const k of keys) {
        const v = b[k];
        expect(v, `${f}: ${k}`).toBeTruthy();
        expect(v, `${f}: ${k} uses a dash`).not.toMatch(/[–—]| - /);
        if (named.includes(k)) expect(v, `${f}: ${k}`).toContain('{{name}}');
      }
      expect(b['speaker.unplugToFinishBattery'], f).toContain('AUX');
    }
  });

  it('each flow asks the plan before it restarts, and does not restart where it says no', () => {
    const flows = {
      'preset store restore': srcContaining("t('settingsView.restoreRebootBody')"),
      'foreign address undo': srcOf('undoForeign'),
      'SSH close (settings)': srcContaining("$('securityRebootBtn')"),
      'SSH close (banner)': srcContaining('if (gsb) gsb.onclick'),
    };
    for (const [name, src] of Object.entries(flows)) {
      const asked = src.indexOf('if (unplugNeeded(plan)) {');
      expect(asked, name).toBeGreaterThan(-1);
      expect(src.indexOf('restartPlanFor(box, { plan: SpeakerRestartPlan })'), name).toBeGreaterThan(-1);
      expect(asked, `${name}: asks after rebooting`).toBeLessThan(src.indexOf('await RebootBox('));
      expect(src.slice(asked, src.indexOf('return;', asked)), name).toContain('unplugText(t, plan,');
    }
    expect(srcContaining("$('securityRebootBtn')")).toContain("'speaker.sshCloseUnplugPending'");
    expect(srcContaining('if (gsb) gsb.onclick')).toContain("'speaker.sshCloseUnplugPending'");
    expect(srcOf('undoForeign')).toContain("'settingsView.foreignUnplugPending'");
    expect(srcContaining("t('settingsView.restoreRebootBody')")).toContain("'settingsView.restoreUnplugPending'");
  });

  it('the name repair and the cloud restore say it too', () => {
    for (const src of [srcOf('runSpeakerAttention'), srcOf('checkBoxIssueBanner')]) {
      const fix = src.slice(src.indexOf('RepairSpeakerName(') - 400);
      expect(fix).toContain('restartPlanFor(box, { plan: SpeakerRestartPlan })');
      expect(fix).toContain("unplugText(t, plan, name || getBoxLabel(box), 'speaker.badNameUnplugPending')");
    }
    const cloud = srcOf('runCloudRestore');
    expect(cloud).toContain('restartPlansFor(boxes, { plan: SpeakerRestartPlan })');
    expect(cloud).toContain('cloudRestoreConfirmBody(boxes, plans)');
    expect(cloud).toContain('r.unplugNeeded');
    expect(cloud).toContain("'speaker.cloudRestoreUnplugPending'");
  });
});

// Follow-up (2026-12-10): the AirPlay optimization switch takes the same rule,
// and the cloud-restore confirmation says "this restarts" only of the
// speakers that really restart.
describe('the AirPlay switch and the cloud-restore confirmation', () => {
  it('sorts speakers into the ones that restart and the ones the owner restarts', () => {
    const a = { host: 'a' }; const b = { host: 'b' }; const c = { host: 'c' };
    expect(splitByRestart([a, b, c], [{ mode: 'agent' }, { mode: 'speaker' }, null]))
      .toEqual({ restarting: [b, c], held: [a] });
    expect(splitByRestart([a, b], [{ mode: 'agent' }, { mode: 'agent', battery: true }]))
      .toEqual({ restarting: [], held: [a, b] });
  });

  it('names in "this restarts" only the speakers that restart, and leaves it out when none does', () => {
    const body = srcOf('cloudRestoreConfirmBody');
    expect(body).toContain('splitByRestart(boxes, plans)');
    expect(body).toMatch(/restarting\.length\s*\?[^:]*'speaker\.cloudRestoreBody', \{ name: names\(restarting\), n: restarting\.length \}/);
    expect(body).toContain("'speaker.cloudRestoreUnplugNote', { name: names(held), n: held.length }");
    const undo = srcOf('undoForeign');
    const ask = undo.slice(undo.indexOf('(unplugNeeded(plan)'), undo.indexOf("'speaker.cloudRestoreAppWarning'"));
    expect(ask.indexOf('cloudRestoreUnplugNote')).toBeLessThan(ask.indexOf('cloudRestoreBody'));
    expect(ask).toMatch(/\?\s*`<p>\$\{escapeHtml\(t\('speaker\.cloudRestoreUnplugNote'[\s\S]*:\s*`<p>\$\{escapeHtml\(t\('speaker\.cloudRestoreBody'/);
  });

  it('the AirPlay switch asks no restart question and says how to finish where the speaker must not reboot', () => {
    const src = srcContaining("sectionId: 'airplayOptSection'");
    const airplay = src.slice(src.indexOf("sectionId: 'airplayOptSection'"));
    expect(airplay).toContain('if (unplugNeeded(await restartPlanFor(box, { plan: SpeakerRestartPlan }))) return true;');
    expect(airplay).toContain("unplugText(t, { battery: !!r.battery }, settingsBoxLabel(box), 'settingsView.airplayOptUnplugPending')");
    expect(airplay).toContain('ms: UNPLUG_HINT_MS');
    expect(airplay).toContain('if (!(r && r.unplug)) setTimeout(deps.discoverBoxes, 60000)');
  });

  it('has the AirPlay words in every bundle, and the help no longer promises a restart', () => {
    const dir = join(here, 'i18n', 'bundles');
    const files = readdirSync(dir).filter((f) => f.endsWith('.json'));
    expect(files.length).toBe(14);
    const en = JSON.parse(readFileSync(join(dir, 'en.json'), 'utf8'));
    expect(en['settingsView.airplayOptHelp']).toContain('takes effect after the speaker restarts');
    for (const f of files) {
      const b = JSON.parse(readFileSync(join(dir, f), 'utf8'));
      for (const k of ['settingsView.airplayOptUnplugPending', 'settingsView.airplayOptHelp']) {
        expect(b[k], `${f}: ${k}`).toBeTruthy();
        expect(b[k], `${f}: ${k} uses a dash`).not.toMatch(/[–—]| - /);
      }
      if (f !== 'en.json') expect(b['settingsView.airplayOptHelp'], f).not.toBe(en['settingsView.airplayOptHelp']);
    }
  });
});

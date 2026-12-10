import { describe, it, expect, vi } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  restartPlanFor, restartConfirmBody, restartSpeaker, restartDoneText, restartAgentOnly,
} from './restartspeaker.js';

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

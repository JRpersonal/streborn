// The banner's "Remove leftovers" button only switched to the settings page, so
// an owner pressed it twice and nothing happened (#1083). Both buttons now run
// one flow; these tests drive it with fakes.
import { describe, it, expect, vi } from 'vitest';
import { runConflictCleanup } from './conflictcleanup.js';
import { allSource, srcOf } from './test/source.js';

const box = { host: '192.0.2.1', port: 8888, friendlyName: 'Office', conflictingMod: 'OpenCloudTouch' };

function fakes({ confirm = [true, false], reply = { removed: ['a', 'b'] } } = {}) {
  const answers = [...confirm];
  return {
    t: (k) => k,
    confirmWarn: vi.fn(async () => answers.shift()),
    showToast: vi.fn(),
    showError: vi.fn(),
    removeConflictingMod: vi.fn(async () => JSON.stringify(reply)),
    rebootBox: vi.fn(async () => {}),
    rediscover: vi.fn(),
    setBusy: vi.fn(),
  };
}

describe('runConflictCleanup', () => {
  it('removes the leftovers after the confirmation and reports the count', async () => {
    const d = fakes();
    expect(await runConflictCleanup(box, d)).toBe(true);
    expect(d.removeConflictingMod).toHaveBeenCalledWith('192.0.2.1', 8888);
    expect(d.showToast).toHaveBeenCalledWith('settingsView.removeConflictDoneToast');
    expect(d.showError).not.toHaveBeenCalled();
    expect(d.setBusy.mock.calls).toEqual([[true], [false]]);
    // Restart declined: the list is refreshed right away.
    expect(d.rebootBox).not.toHaveBeenCalled();
    expect(d.rediscover).toHaveBeenCalledWith(0);
  });

  it('does nothing at all when the owner cancels', async () => {
    const d = fakes({ confirm: [false] });
    expect(await runConflictCleanup(box, d)).toBe(false);
    expect(d.removeConflictingMod).not.toHaveBeenCalled();
    expect(d.setBusy).not.toHaveBeenCalled();
  });

  it('restarts the speaker when asked and refreshes once it is back', async () => {
    const d = fakes({ confirm: [true, true] });
    await runConflictCleanup(box, d);
    expect(d.rebootBox).toHaveBeenCalledWith('192.0.2.1', 8888);
    expect(d.rediscover).toHaveBeenCalledWith(35000);
  });

  it('reports a cleanup that removed nothing as a problem', async () => {
    const d = fakes({ reply: { removed: [] } });
    await runConflictCleanup(box, d);
    expect(d.showError).toHaveBeenCalled();
    expect(d.showToast).not.toHaveBeenCalledWith('settingsView.removeConflictDoneToast');
  });

  it('shows the error and releases the button when the speaker refuses', async () => {
    const d = fakes();
    d.removeConflictingMod = vi.fn(async () => { throw new Error('boom'); });
    expect(await runConflictCleanup(box, d)).toBe(false);
    expect(d.showError).toHaveBeenCalled();
    expect(d.setBusy.mock.calls.at(-1)).toEqual([false]);
  });
});

// A speaker a software restart can leave dark for hours (2026-12-10): the
// cleanup does its part, offers no restart and tells the owner to unplug it.
describe('runConflictCleanup on a speaker that must not restart by software', () => {
  it('asks no restart question and says how to finish by hand', async () => {
    const d = fakes({ confirm: [true, true] });
    d.restartPlan = vi.fn(async () => ({ mode: 'agent', battery: false }));
    expect(await runConflictCleanup(box, d)).toBe(true);
    expect(d.restartPlan).toHaveBeenCalledWith('192.0.2.1', 8888);
    expect(d.confirmWarn).toHaveBeenCalledTimes(1);
    expect(d.rebootBox).not.toHaveBeenCalled();
    const [msg, ms] = d.showToast.mock.calls.at(-1);
    expect(msg).toContain('settingsView.removeConflictDoneToast');
    expect(msg).toContain('settingsView.removeConflictUnplugPending');
    expect(msg).toContain('speaker.unplugToFinish');
    expect(ms).toBeGreaterThanOrEqual(12000);
    expect(d.rediscover).toHaveBeenCalledWith(0);
  });

  it('gives a Portable the AUX way, and puts it into the error dialog when the cleanup fell short', async () => {
    const d = fakes({ confirm: [true, true], reply: { removed: [], stillDetected: true, mod: 'OpenCloudTouch' } });
    d.restartPlan = vi.fn(async () => ({ mode: 'agent', battery: true }));
    await runConflictCleanup(box, d);
    expect(d.rebootBox).not.toHaveBeenCalled();
    expect(String(d.showError.mock.calls.at(-1)[0])).toContain('speaker.unplugToFinishBattery');
  });

  it('keeps the restart offer on a speaker that reboots, and on an agent without the plan', async () => {
    for (const plan of [{ mode: 'speaker' }, { mode: '' }, null]) {
      const d = fakes({ confirm: [true, true] });
      d.restartPlan = vi.fn(async () => plan);
      await runConflictCleanup(box, d);
      expect(d.confirmWarn).toHaveBeenCalledTimes(2);
      expect(d.rebootBox).toHaveBeenCalledWith('192.0.2.1', 8888);
    }
    const d = fakes({ confirm: [true, true] });
    d.restartPlan = vi.fn(async () => { throw new Error('MISSING_BINDING: SpeakerRestartPlan'); });
    await runConflictCleanup(box, d);
    expect(d.rebootBox).toHaveBeenCalledTimes(1);
  });

  it('every caller hands it the plan', () => {
    const src = allSource();
    const calls = src.split('runConflictCleanup(').length - 1;
    // One definition, three callers (the banner, the attention note, Speaker settings).
    expect(calls).toBeGreaterThanOrEqual(4);
    expect(src.split('restartPlan: SpeakerRestartPlan,').length - 1).toBe(calls - 1);
  });
});

describe('both buttons run the same flow', () => {
  it('the banner button removes, it does not just switch pages', () => {
    const banner = srcOf('checkBoxIssueBanner');
    const wiring = banner.slice(banner.indexOf("const cb = $('boxIssueConflictBtn')"), banner.indexOf("const d = $('boxIssueDismissBtn')"));
    expect(wiring).toContain('runConflictCleanup(conflict[0]');
    expect(wiring).not.toContain("switchView('settings')");
  });

  it('the settings button uses it too', () => {
    expect(allSource()).toContain('runConflictCleanup(box,');
  });
});

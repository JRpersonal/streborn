// update/resume.js: an update the app was stopped in the middle of is finished
// at the next start (#2694). The speakers that only miss their Spotify engine
// get it with a line on screen while it goes over, the ones the update never
// reached are pointed out, and without an interrupted run nothing happens.
import { describe, it, expect, vi, beforeEach } from 'vitest';

const api = {
  PlanUpdateResume: vi.fn(),
  ResumeUpdates: vi.fn(),
};
vi.mock('../api.js', () => api);
const toasts = [];
vi.mock('../utils.js', () => ({
  showToast: (msg, ms) => toasts.push({ msg, ms }),
  escapeAttr: (s) => s,
}));

const { setLocale, t } = await import('../i18n/index.js');
const depsMod = await import('./deps.js');
const { initUpdateFlow } = depsMod;
const { ustate } = await import('./state.js');

const THREE = [
  { host: '192.0.2.60', port: 8888, name: 'Kitchen', engineOnly: true },
  { host: '192.0.2.239', port: 8888, name: 'Bath', engineOnly: true },
  { host: '192.0.2.4', port: 8888, name: 'Office', engineOnly: true },
];

const resume = await import('./resume.js');

// Each test is a fresh session: the step runs once per session.
async function freshResume() {
  resume.resetResumeForTests();
  return resume;
}

beforeEach(() => {
  setLocale('en');
  toasts.length = 0;
  api.PlanUpdateResume.mockReset();
  api.ResumeUpdates.mockReset();
  initUpdateFlow({ discoverBoxes: vi.fn(async () => {}), checkBoxUpdate: vi.fn() });
  ustate.updateAllBusy = false;
  ustate.boxUpdateBusy = false;
});

describe('the words', () => {
  it('says which update is being finished, and that it is Spotify', async () => {
    const { resumeText } = await freshResume();
    expect(resumeText(THREE, t)).toBe('Finishing the update of 3 speakers: Spotify');
    expect(resumeText(THREE.slice(0, 1), t)).toBe('Finishing the update of Kitchen: Spotify');
    setLocale('de');
    expect(resumeText(THREE, t)).toBe('Das Update von 3 Lautsprechern wird abgeschlossen: Spotify');
  });

  it('closes with what came of it', async () => {
    const { resumeResultText } = await freshResume();
    const done = THREE.map((g) => ({ host: g.host, name: g.name, outcome: 'done' }));
    expect(resumeResultText(done, [], t)).toBe('The update of 3 speakers is finished: Spotify is back.');
    expect(resumeResultText(done.slice(0, 1), [], t)).toBe('The update of Kitchen is finished: Spotify is back.');
    const mixed = [done[0], { host: '192.0.2.4', name: 'Office', outcome: 'partial' }];
    const text = resumeResultText(mixed, [{ host: '192.0.2.5', name: 'Hall' }], t);
    expect(text).toContain('The update of Kitchen is finished: Spotify is back.');
    expect(text).toContain(t('update.engineMissing', { name: 'Office' }));
    expect(text).toContain(t('update.leftUnfinished', { name: 'Hall' }));
  });
});

describe('resumeInterruptedUpdates', () => {
  it('delivers the engines of an interrupted run, saying so while it runs', async () => {
    const { resumeInterruptedUpdates, resumeChecked } = await freshResume();
    api.PlanUpdateResume.mockResolvedValue({ engines: THREE, unfinished: [] });
    let busyDuringRun = false;
    api.ResumeUpdates.mockImplementation(async (targets) => {
      busyDuringRun = ustate.updateAllBusy;
      return { rows: targets.map((g) => ({ host: g.host, name: g.name, outcome: 'done', engineDelivered: true })) };
    });
    expect(resumeChecked()).toBe(false);
    await resumeInterruptedUpdates();
    expect(api.ResumeUpdates).toHaveBeenCalledWith(THREE);
    expect(busyDuringRun).toBe(true);
    expect(ustate.updateAllBusy).toBe(false);
    expect(toasts[0]).toEqual({ msg: 'Finishing the update of 3 speakers: Spotify', ms: 0 });
    expect(toasts[toasts.length - 1].msg).toBe('The update of 3 speakers is finished: Spotify is back.');
    expect(resumeChecked()).toBe(true);
    expect(depsMod.deps.checkBoxUpdate).toHaveBeenCalled();
  });

  it('points out a speaker the update never reached, and sends nothing', async () => {
    const { resumeInterruptedUpdates } = await freshResume();
    api.PlanUpdateResume.mockResolvedValue({ engines: [], unfinished: [{ host: '192.0.2.5', name: 'Hall', target: 'v1.20.5' }] });
    await resumeInterruptedUpdates();
    expect(api.ResumeUpdates).not.toHaveBeenCalled();
    expect(toasts.map((x) => x.msg)).toEqual([t('update.leftUnfinished', { name: 'Hall' })]);
  });

  it('does nothing without an interrupted run, and only once per session', async () => {
    const { resumeInterruptedUpdates, resumeChecked } = await freshResume();
    api.PlanUpdateResume.mockResolvedValue({ engines: [], unfinished: [] });
    await resumeInterruptedUpdates();
    await resumeInterruptedUpdates();
    expect(api.PlanUpdateResume).toHaveBeenCalledTimes(1);
    expect(api.ResumeUpdates).not.toHaveBeenCalled();
    expect(toasts).toEqual([]);
    expect(resumeChecked()).toBe(true);
  });

  it('leaves the speakers to an update that is already running', async () => {
    const { resumeInterruptedUpdates, resumeChecked } = await freshResume();
    ustate.updateAllBusy = true;
    await resumeInterruptedUpdates();
    expect(api.PlanUpdateResume).not.toHaveBeenCalled();
    expect(resumeChecked()).toBe(true);
  });
});

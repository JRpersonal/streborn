// The alarm clock in Speaker settings (discussion #2090): until now alarms
// could only be set on the speaker's phone page. The app edits the same
// document behind GET/PUT /api/alarms, with the revision the phone page sends
// too (#1918), so neither editor overwrites the other.

import { test, expect } from '../fixtures.mjs';

const PRESETS = [
  { slot: 1, name: 'NDR 1 Niedersachsen' },
  { slot: 2, name: 'Deutschlandfunk' },
];

function alarmDoc() {
  return {
    zone: 'Europe/Berlin',
    alarms: [
      { id: 'a1', enabled: true, hour: 6, minute: 45, days: [1, 2, 3, 4, 5], slot: 2, volume: 20, autoOff: 60, snooze: 9 },
      { id: 'a2', enabled: false, hour: 9, minute: 0, days: [0, 6], slot: 1, autoOff: 120, snooze: 9 },
    ],
    skipDates: ['2026-12-24'],
    rev: 4,
    status: { clockTrusted: true, zoneResolved: true, nextFire: '2026-11-25T05:45:00Z', maxSkipDates: 60 },
  };
}

// A speaker that keeps the document and answers like the agent does: the
// stored revision on GET, 409 with the current document on a stale PUT.
async function speakerWithAlarms(page) {
  let doc = alarmDoc();
  const puts = [];
  await page.route('**/api/alarms', async (route) => {
    const req = route.request();
    if (req.method() === 'PUT') {
      const body = JSON.parse(req.postData() || '{}');
      puts.push(body);
      if (typeof body.rev === 'number' && body.rev !== doc.rev) {
        return route.fulfill({ status: 409, contentType: 'application/json', body: JSON.stringify(doc) });
      }
      doc = { ...doc, zone: body.zone, alarms: body.alarms.map((a, i) => ({ ...a, id: a.id || `n${i}` })), skipDates: body.skipDates, rev: doc.rev + 1 };
    }
    return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(doc) });
  });
  return { puts, get doc() { return doc; }, set doc(d) { doc = d; } };
}

async function openAlarms(page) {
  await page.locator('.tab-btn[data-view="settings"]').click();
  const group = page.locator('#settingsBody details.settings-group', { has: page.locator('#alarmsSection') });
  await group.locator('summary').click();
  const sec = page.locator('#alarmsSection');
  await expect(sec.locator('.alarms-row')).toHaveCount(2);
  return sec;
}

test.describe('classic layout: alarm clock in Speaker settings', () => {
  test.use({ ui2: false, appLocale: 'en', scenario: { bindings: { GetPresets: { value: PRESETS } } } });

  test('lists the speaker\'s alarms with their days and keys', async ({ app }) => {
    const { page } = app;
    await speakerWithAlarms(page);
    const sec = await openAlarms(page);
    const first = sec.locator('.alarms-row').first();
    await expect(first.locator('.alarms-what')).toHaveText('Mo Tu We Th Fr · Key 2 · Deutschlandfunk');
    await expect(first.locator('input[type="checkbox"]')).toBeChecked();
    await expect(sec.locator('.alarms-row').nth(1).locator('.alarms-what')).toHaveText('Sa Su · Key 1 · NDR 1 Niedersachsen');
    await expect(sec.locator('#alarmsSum')).toContainText('Next:');
    await expect(sec.locator('#alarmsZone')).toHaveText('Times are in Europe/Berlin');
    await expect(sec.locator('.alarms-chip')).toHaveCount(1);
  });

  test('edits an alarm and saves it with the revision it was read at', async ({ app }) => {
    const { page } = app;
    const spk = await speakerWithAlarms(page);
    const sec = await openAlarms(page);
    await sec.locator('[data-alarm-edit="0"]').click();
    await sec.locator('#alarmsTime').fill('07:15');
    await sec.locator('[data-alarm-day="6"]').click(); // add Saturday
    await sec.locator('#alarmsSlot').selectOption('1');
    await sec.locator('#alarmsOff').selectOption('at');
    await sec.locator('#alarmsOffAt').fill('08:30');
    await sec.locator('#alarmsSave').click();
    await expect(sec.locator('.alarms-row')).toHaveCount(2);
    expect(spk.puts).toHaveLength(1);
    const sent = spk.puts[0];
    expect(sent.rev).toBe(4);
    expect(sent.skipDates).toEqual(['2026-12-24']);
    expect(sent.alarms[0]).toMatchObject({ id: 'a1', hour: 7, minute: 15, slot: 1, offAt: '08:30', autoOff: 0, enabled: true });
    expect(sent.alarms[0].days.sort()).toEqual([1, 2, 3, 4, 5, 6]);
    await expect(sec.locator('.alarms-row').first().locator('.alarms-what')).toHaveText('Mo Tu We Th Fr Sa · Key 1 · NDR 1 Niedersachsen');
  });

  test('switching an alarm on survives a save from the phone in between', async ({ app }) => {
    const { page } = app;
    const spk = await speakerWithAlarms(page);
    const sec = await openAlarms(page);
    // The phone page deletes the first alarm meanwhile.
    spk.doc = { ...spk.doc, alarms: [spk.doc.alarms[1]], rev: 5 };
    await sec.locator('.alarms-row').nth(1).locator('input[type="checkbox"]').check();
    await expect(sec.locator('.alarms-row')).toHaveCount(1);
    expect(spk.puts).toHaveLength(2);
    expect(spk.puts[1].rev).toBe(5);
    expect(spk.puts[1].alarms).toEqual([expect.objectContaining({ id: 'a2', enabled: true })]);
    await expect(sec.locator('.alarms-row input[type="checkbox"]')).toBeChecked();
  });

  test('adds a new alarm and refuses one without days', async ({ app }) => {
    const { page } = app;
    const spk = await speakerWithAlarms(page);
    const sec = await openAlarms(page);
    await sec.locator('#alarmsAdd').click();
    for (const d of [1, 2, 3, 4, 5]) await sec.locator(`[data-alarm-day="${d}"]`).click();
    await sec.locator('#alarmsSave').click();
    expect(spk.puts).toHaveLength(0);
    // Said in the card, not in a dialog, and the editor stays open for the fix.
    await expect(sec.locator('#alarmsMsg')).toHaveText('The alarm could not be saved.');
    await expect(page.locator('#errorModal')).toBeHidden();
    await expect(sec.locator('#alarmsSave')).toBeVisible();
    await sec.locator('[data-alarm-day="0"]').click();
    await sec.locator('#alarmsSave').click();
    await expect(sec.locator('.alarms-row')).toHaveCount(3);
    expect(spk.puts[0].alarms[2]).toMatchObject({ id: '', hour: 7, minute: 0, days: [0], slot: 1 });
  });

  // Fade in (Ideas discussion #1994): an alarm saved before the option opens
  // with it off and keeps it off unless ticked; a new alarm starts with it on,
  // greyed out while the volume says "Leave as it is".
  test('saves the fade-in with the alarm, and a new alarm starts with it on', async ({ app }) => {
    const { page } = app;
    const spk = await speakerWithAlarms(page);
    const sec = await openAlarms(page);
    await sec.locator('[data-alarm-edit="0"]').click();
    const fade = sec.locator('#alarmsFadeIn');
    await expect(fade).not.toBeChecked();
    await expect(fade).toBeEnabled();
    await expect(sec.locator('#alarmsFadeInRow')).toContainText('Fade in slowly');
    await fade.check();
    await sec.locator('#alarmsSave').click();
    await expect(sec.locator('.alarms-row')).toHaveCount(2);
    expect(spk.puts[0].alarms[0]).toMatchObject({ id: 'a1', volume: 20, fadeIn: true });
    // The other alarm was not touched and carries no field.
    expect('fadeIn' in spk.puts[0].alarms[1]).toBe(false);

    await sec.locator('#alarmsAdd').click();
    await expect(fade).toBeChecked();
    await expect(fade).toBeDisabled();
    await sec.locator('#alarmsVol').fill('30');
    await expect(fade).toBeEnabled();
    if (process.env.E2E_SHOTS) {
      await sec.locator('.alarms-editor').screenshot({ path: `${process.env.E2E_SHOTS}/alarm-fade-in-editor-en.png`, animations: 'disabled' });
    }
    await sec.locator('[data-alarm-day="0"]').click();
    await sec.locator('#alarmsSave').click();
    await expect(sec.locator('.alarms-row')).toHaveCount(3);
    expect(spk.puts[1].alarms[2]).toMatchObject({ volume: 30, fadeIn: true });
  });

  test('adds and removes a day without an alarm', async ({ app }) => {
    const { page } = app;
    const spk = await speakerWithAlarms(page);
    const sec = await openAlarms(page);
    await sec.locator('#alarmsSkipDate').fill('2026-12-31');
    await sec.locator('#alarmsSkipAdd').click();
    await expect(sec.locator('.alarms-chip')).toHaveCount(2);
    expect(spk.puts[0].skipDates).toEqual(['2026-12-24', '2026-12-31']);
    await sec.locator('.alarms-chip-x').first().click();
    await expect(sec.locator('.alarms-chip')).toHaveCount(1);
    expect(spk.puts[1].skipDates).toEqual(['2026-12-31']);
  });

  test('says so when the speaker\'s STR has no alarm clock yet', async ({ app }) => {
    const { page } = app;
    await page.route('**/api/alarms', (route) => route.fulfill({ status: 200, contentType: 'text/html', body: '<!doctype html><title>STR</title>' }));
    await page.locator('.tab-btn[data-view="settings"]').click();
    const group = page.locator('#settingsBody details.settings-group', { has: page.locator('#alarmsSection') });
    await group.locator('summary').click();
    await expect(page.locator('#alarmsSum')).toHaveText('The STR version on this speaker has no alarm clock yet. Update the speaker first.');
    await expect(page.locator('#alarmsAddRow')).toBeHidden();
  });

  test('screenshot', async ({ app }) => {
    test.skip(!process.env.SHOOT_DIR, 'only when shooting');
    const { page } = app;
    await speakerWithAlarms(page);
    const sec = await openAlarms(page);
    await sec.screenshot({ path: `${process.env.SHOOT_DIR}/alarms-list-en.png`, animations: 'disabled' });
    await sec.locator('[data-alarm-edit="0"]').click();
    await sec.screenshot({ path: `${process.env.SHOOT_DIR}/alarms-editor-en.png`, animations: 'disabled' });
  });
});

test.describe('classic layout: alarm clock, German', () => {
  test.use({ ui2: false, appLocale: 'de', scenario: { bindings: { GetPresets: { value: PRESETS } } } });

  test('screenshot', async ({ app }) => {
    test.skip(!process.env.SHOOT_DIR, 'only when shooting');
    const { page } = app;
    await speakerWithAlarms(page);
    const sec = await openAlarms(page);
    await expect(sec.locator('.alarms-row').first().locator('.alarms-what')).toHaveText('Mo Di Mi Do Fr · Taste 2 · Deutschlandfunk');
    await sec.screenshot({ path: `${process.env.SHOOT_DIR}/alarms-list-de.png`, animations: 'disabled' });
    await sec.locator('[data-alarm-edit="0"]').click();
    await sec.screenshot({ path: `${process.env.SHOOT_DIR}/alarms-editor-de.png`, animations: 'disabled' });
  });
});

// A whole range of days in one step (Ideas discussion #2312: "pick whole
// weeks at once instead of saving every day on its own"). The speaker still
// gets single days; the list shows a run of them as one chip.
test.describe('classic layout: alarm pause over a range of days', () => {
  // The page clock stands on 2026-10-23, so every day below is still to come.
  test.use({ ui2: false, appLocale: 'en', fakeClock: true, scenario: { bindings: { GetPresets: { value: PRESETS } } } });

  test('pauses a range in one step, opens it, and removes it at once', async ({ app }) => {
    const { page } = app;
    const spk = await speakerWithAlarms(page);
    const sec = await openAlarms(page);
    await sec.locator('#alarmsSkipDate').fill('2026-12-28');
    await sec.locator('#alarmsSkipTo').fill('2027-01-06');
    await sec.locator('#alarmsSkipAdd').click();
    await expect(sec.locator('.alarms-chip-run')).toHaveCount(1);
    expect(spk.puts).toHaveLength(1);
    expect(spk.puts[0].skipDates).toEqual([
      '2026-12-24', '2026-12-28', '2026-12-29', '2026-12-30', '2026-12-31',
      '2027-01-01', '2027-01-02', '2027-01-03', '2027-01-04', '2027-01-05', '2027-01-06',
    ]);
    // Ten days are one chip, not ten.
    await expect(sec.locator('.alarms-chip')).toHaveCount(2);
    const run = sec.locator('.alarms-chip-run');
    await expect(run).toContainText(' to ');
    if (process.env.E2E_SHOTS) {
      await sec.locator('.alarms-skip').screenshot({ path: `${process.env.E2E_SHOTS}/alarm-skip-range-en.png`, animations: 'disabled', style: '#toast { display: none !important; }' });
    }

    // Its label opens the single days; one of them goes on its own.
    await run.locator('[data-skip-open]').click();
    await expect(sec.locator('.alarms-chip-day')).toHaveCount(10);
    await sec.locator('.alarms-chip-day [data-skip-del="2027-01-01"]').click();
    await expect.poll(() => spk.puts.length).toBe(2);
    expect(spk.puts[1].skipDates).not.toContain('2027-01-01');
    expect(spk.puts[1].skipDates).toHaveLength(10);
    // The run split in two around it.
    await expect(sec.locator('.alarms-chip-run')).toHaveCount(2);

    // The cross on a run takes all of its days.
    await sec.locator('.alarms-chip-run').last().locator('.alarms-chip-x').click();
    await expect.poll(() => spk.puts.length).toBe(3);
    expect(spk.puts[2].skipDates).toEqual(['2026-12-24', '2026-12-28', '2026-12-29', '2026-12-30', '2026-12-31']);
    await expect(sec.locator('.alarms-chip-run')).toHaveCount(1);
  });

  test('says why a range cannot go on, and saves nothing', async ({ app }) => {
    const { page } = app;
    const spk = await speakerWithAlarms(page);
    const sec = await openAlarms(page);
    await sec.locator('#alarmsSkipDate').fill('2026-12-30');
    await sec.locator('#alarmsSkipTo').fill('2026-12-28');
    await sec.locator('#alarmsSkipAdd').click();
    await expect(sec.locator('#alarmsMsg')).toHaveText('The last day comes before the first one.');

    // The speaker keeps 60 days here; 70 more and the one on the list make 71.
    await sec.locator('#alarmsSkipDate').fill('2027-01-01');
    await sec.locator('#alarmsSkipTo').fill('2027-03-11');
    await sec.locator('#alarmsSkipAdd').click();
    await expect(sec.locator('#alarmsMsg')).toHaveText('That makes 71 days without an alarm, but the speaker keeps at most 60. Shorten the range or remove other days first.');
    expect(spk.puts).toHaveLength(0);
  });
});

test.describe('classic layout: alarm pause over a range of days, German', () => {
  test.use({ ui2: false, appLocale: 'de', fakeClock: true, scenario: { bindings: { GetPresets: { value: PRESETS } } } });

  test('shows the range compactly', async ({ app }) => {
    const { page } = app;
    await speakerWithAlarms(page);
    const sec = await openAlarms(page);
    await sec.locator('#alarmsSkipDate').fill('2026-12-28');
    await sec.locator('#alarmsSkipTo').fill('2027-01-06');
    await sec.locator('#alarmsSkipAdd').click();
    await expect(sec.locator('.alarms-chip-run [data-skip-open]')).toHaveText(/^28\.12\. bis 6\.1\./);
    if (process.env.E2E_SHOTS) {
      await sec.locator('.alarms-skip').screenshot({ path: `${process.env.E2E_SHOTS}/alarm-skip-range-de.png`, animations: 'disabled', style: '#toast { display: none !important; }' });
    }
  });
});

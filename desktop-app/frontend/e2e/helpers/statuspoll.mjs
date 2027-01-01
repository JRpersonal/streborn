// helpers/statuspoll.mjs: how long to wait for something the app only learns
// from its next status poll.
//
// The app reads the status every 5 s on the Music tab while something plays,
// and every 15 s otherwise (main.js nextStatusDelayMs). The first round after
// the page loads always comes after 15 s: it is set up before the app knows
// what plays. A test that changes the status right after the load with
// mock.set and then waits 15 s ends its wait in the same moment the poll comes,
// and passes or fails by a few hundred milliseconds. So wait for a whole slow
// round and leave room on top:
//
//   await mock.set('Status', { value: xml });
//   await expect(line).toHaveText('Standby', NEXT_STATUS);

const SLOW_ROUND_MS = 15_000;

export const NEXT_STATUS = { timeout: SLOW_ROUND_MS + 7_000 };

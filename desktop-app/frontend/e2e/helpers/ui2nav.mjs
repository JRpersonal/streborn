// How a user reaches a view in the UI 2.0 preview, for the specs that open a
// view by its classic name. Since phase 3 three classic tabs live under one
// tab, Speakers (src/shell2/speakers/routes.js):
//
//   settings   Speakers (it opens on the settings of the speaker you control)
//   multiroom  Speakers > Groups
//   setup      Speakers > Add speaker
//
// Every other view has its own tab in the row above the page. The caller waits for what the
// view shows once loaded (each spec knows its own marker); with a fake clock
// it advances the clock between the clicks (tick).

const AREA_PLACE = {
  settings: '',
  multiroom: '#ui2SpkSubnav .spa-sub[data-route="groups"]',
  setup: '#ui2SpkSubnav .spa-sub[data-route="add"]',
};

export async function openUi2View(page, view, { tick } = {}) {
  const place = AREA_PLACE[view];
  const inArea = place !== undefined;
  await page.locator(`#ui2Tabs .ui2-nav-item[data-view="${inArea ? 'speakers' : view}"]`).click();
  if (!place) return;
  if (tick) await tick();
  await page.locator(place).click();
}

// A click on a wizard button a moment after the last one, at the same spot, is
// taken for the second half of a double-click and dropped
// (src/shell2/setup/press.js). A spec that means its click waits for that
// moment to pass, as a reader would. With a fake clock the spec advances it.
import { expect } from '@playwright/test';

export const settled = (page) => expect(page.locator('[data-settling]')).toHaveCount(0);

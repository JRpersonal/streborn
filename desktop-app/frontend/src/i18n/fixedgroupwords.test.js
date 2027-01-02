import { describe, expect, it } from 'vitest';
import de from './bundles/de.json';
import tr from './bundles/tr.json';
import uk from './bundles/uk.json';

// One name for a fixed group in every sentence: these still had the old one,
// or a wrong ending.
describe('the words for a fixed group', () => {
  it('are the same in every sentence', () => {
    expect(de['multiroom.stereoBlockedByGroup']).toContain('einer gespeicherten festen Gruppe');
    expect(tr['update.groupNote']).toContain('Sabit bir grup');
    expect(uk['ui2.speakers.list.groupMember']).toBe('У сталій групі {{name}}');
    expect(uk['ui2.speakers.list.groupsText']).toBe('Стереопари й сталі групи');
    expect(uk['ui2.speakers.list.groupsLabel']).toBe('Налаштувати стереопари й сталі групи');
  });
});

// The Deezer card asks owners to write to Deezer support: since October 2025
// Deezer registers no API apps for private persons, and that is the one door
// that would let ST Reborn sign a speaker in. The card offers Deezer's help
// centre and a ready message, like the Spotify refusal notice does.
import { describe, it, expect, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { setLocale, t } from '../i18n/index.js';

vi.mock('../api.js', () => ({
  DeezerStatus: vi.fn(), DeezerRecheck: vi.fn(), UnlinkMusicService: vi.fn(),
  DeezerHousehold: vi.fn(), DeezerCopyLogin: vi.fn(), DeezerUseOlderLogin: vi.fn(),
  BrowserOpenURL: vi.fn(), ClipboardSetText: vi.fn(),
}));
vi.mock('./settings/shared.js', () => ({ confirmFor: vi.fn() }));

const { deezerSupportHTML, deezerSupportCopy, deezerSupportText, DEEZER_SUPPORT_URL, DEEZER_IDEA_URL, COPIED_MS } = await import('./deezercard.js');

setLocale('en');

describe('Deezer support', () => {
  it('draws the vote box: title, why, four steps, the vote first and both support buttons', () => {
    const html = deezerSupportHTML(t);
    expect(html).toContain('class="deezer-vote"');
    expect(html).toContain('Help bring Deezer back: vote at Deezer');
    expect(html).toContain('by votes and comments');
    expect((html.match(/<li>/g) || []).length).toBe(4);
    expect(html).toContain('Upvote');
    expect(html).toContain('your speaker model');
    expect(html.indexOf('id="deezerSupportVote"')).toBeGreaterThan(-1);
    expect(html.indexOf('id="deezerSupportVote"')).toBeLessThan(html.indexOf('id="deezerSupportOpen"'));
    expect(html).toContain('Vote at Deezer');
    expect(html).toContain('id="deezerSupportCopy"');
    expect(html).toContain('Copy a message for Deezer');
  });

  it('opens Deezer\'s own help centre', () => {
    expect(DEEZER_SUPPORT_URL).toBe('https://support.deezer.com/');
  });

  // Deezer support sends owners to its ideas forum; every vote has to land
  // on the one idea, never on the forum's front page.
  it('sends the vote to the one idea in the Deezer Community', () => {
    expect(DEEZER_IDEA_URL).toMatch(/^https:\/\/en\.deezercommunity\.com\/ideas\/[a-z0-9-]+-83639$/);
  });

  it('copies the message and says Copied for a moment', async () => {
    const btn = { textContent: 'Copy a message for Deezer' };
    const copy = vi.fn().mockResolvedValue(true);
    let undo;
    const later = vi.fn((fn, ms) => { undo = fn; expect(ms).toBe(COPIED_MS); });
    expect(await deezerSupportCopy(btn, { copy, later, t })).toBe(true);
    const text = copy.mock.calls[0][0];
    expect(text).toContain('ST Reborn');
    expect(text).toContain('personal API access');
    // The message names the idea, so Deezer support sees the votes behind it.
    expect(text).toBe(deezerSupportText(t));
    expect(text.endsWith(DEEZER_IDEA_URL)).toBe(true);
    expect(btn.textContent).toBe('Copied');
    undo();
    expect(btn.textContent).toBe('Copy a message for Deezer');
  });

  it('leaves the button alone when the clipboard refuses', async () => {
    const btn = { textContent: 'x' };
    expect(await deezerSupportCopy(btn, { copy: () => false, later: vi.fn(), t })).toBe(false);
    expect(btn.textContent).toBe('x');
  });

  it('has its texts in every language', () => {
    for (const lang of ['ar', 'de', 'en', 'es', 'fr', 'it', 'ja', 'lt', 'lv', 'nl', 'pl', 'cs', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi']) {
      const b = JSON.parse(readFileSync(new URL(`../i18n/bundles/${lang}.json`, import.meta.url), 'utf8'));
      for (const k of ['deezer.support', 'deezer.supportVote', 'deezer.voteTitle', 'deezer.voteStep1', 'deezer.voteStep2',
        'deezer.voteStep3', 'deezer.voteStep4', 'deezer.supportIdeaLine', 'deezer.supportOpen', 'deezer.supportCopy', 'deezer.supportCopied', 'deezer.supportMessage']) {
        expect(b[k], `${lang} ${k}`).toBeTruthy();
      }
      expect(b['deezer.supportMessage'], lang).toContain('ST Reborn');
      expect(b['deezer.supportIdeaLine'], lang).toContain('{{url}}');
      expect(b['deezer.voteStep3'], lang).toContain('Upvote');
    }
  });
});

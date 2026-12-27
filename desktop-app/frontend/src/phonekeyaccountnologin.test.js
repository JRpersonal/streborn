import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

// The phone remote (internal/webui/assets/index.html) for a Liked Songs key
// whose account has no login on the speaker (discussion #1077, issue 38): the
// agent refuses the press with spotify-key-account-no-login, or a hardware
// press leaves the key note key-account-no-login, and the page names whose
// login is missing and how to bring it back. Lifted off the served page, like
// phonepairfollower.test.js, because that page has no bundler.

const here = dirname(fileURLToPath(import.meta.url));
const page = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8');

function lift(signature) {
  const start = page.indexOf(signature);
  expect(start, `${signature} missing from the phone page`).toBeGreaterThan(-1);
  const end = page.indexOf('\n}\n', start);
  return page.slice(start, end + 2);
}

const src = [lift('function fmt('), lift('function playRefusal('), lift('function keyNoteWords(')].join('\n');
const T = {
  knNoAcctLoginNamed: 'NAMED {account} {account}',
  knNoAcctLogin: 'UNNAMED',
  knLoginMissingNamed: 'MISSING {account}',
  knLoginMissing: 'MISSING',
  spNeedPick: 'pick',
};
const { playRefusal, keyNoteWords } = new Function('T', `${src}; return { playRefusal, keyNoteWords };`)(T);

describe('phone page, a key whose account has no login here', () => {
  it('names the account from the refusal, or says it without a name', () => {
    expect(playRefusal({ code: 'spotify-key-account-no-login', account: 'Grace' })).toBe('NAMED Grace Grace');
    expect(playRefusal({ code: 'spotify-key-account-no-login' })).toBe('UNNAMED');
    expect(playRefusal({ code: 'spotify-not-logged-in' })).toBe('pick');
  });

  it('does not call a playlist key the account\'s own list (#1587)', () => {
    const code = 'spotify-key-account-no-login';
    expect(playRefusal({ code, reason: 'login-missing', account: 'Grace' })).toBe('MISSING Grace');
    expect(playRefusal({ code, reason: 'login-missing' })).toBe('MISSING');
  });

  it('shows the key note of a hardware press', () => {
    expect(keyNoteWords({ code: 'key-account-no-login', account: 'Grace' })).toBe('NAMED Grace Grace');
    expect(keyNoteWords({ code: 'key-account-no-login', account: '' })).toBe('UNNAMED');
  });

  it('has both sentences in every language of the page', () => {
    const langs = page.match(/^ {2}'?[a-zA-Z-]+'?:\{.*knRefused:".*$/gm) || [];
    expect(langs.length).toBe(20);
    for (const line of langs) {
      expect(line).toMatch(/knNoAcctLoginNamed:"[^"]*\{account\}[^"]*"/);
      expect(line).toMatch(/knNoAcctLogin:"[^"]+"/);
    }
  });
});

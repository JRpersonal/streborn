import { describe, it, expect } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { wingetOutcomeView, wingetFailureView } from './wingetupdate.js';
import en from './i18n/bundles/en.json';
import de from './i18n/bundles/de.json';

const t = (key, vars) => `${key}${vars ? JSON.stringify(vars) : ''}`;
const CMD = 'winget upgrade --id JRpersonal.STReborn --exact --silent --accept-source-agreements --accept-package-agreements';

describe('winget app update', () => {
  it('says the app closes when the helper started', () => {
    const v = wingetOutcomeView({ started: true, fallback: false, command: CMD, reason: 'started' }, t);
    expect(v).toEqual({ kind: 'started', text: 'banner.wingetStarted' });
  });

  // winget-pkgs is days behind a release: v1.20.1 was answered with "not
  // offered yet, run this in a terminal" while winget still carried 1.12.1.
  // The update now just continues from the download.
  it('updates from the download whenever winget is not the way', () => {
    for (const reason of ['not-offered', 'winget-not-found', 'start-failed', 'failed-last-run', 'not-winget']) {
      expect(wingetOutcomeView({ started: false, fallback: true, command: CMD, reason }, t), reason)
        .toEqual({ kind: 'download' });
    }
  });

  it('updates from the download when the answer is garbage', () => {
    expect(wingetOutcomeView(null, t).kind).toBe('download');
    expect(wingetOutcomeView('x', t).kind).toBe('download');
    expect(wingetOutcomeView({ started: 'yes' }, t).kind).toBe('download');
    expect(wingetOutcomeView({ started: true, fallback: true }, t).kind).toBe('download');
  });

  it('notes a failed upgrade from the previous run with the exit code, and no command', () => {
    expect(wingetFailureView(null, t)).toBeNull();
    expect(wingetFailureView({ failed: false }, t)).toBeNull();
    const v = wingetFailureView({ failed: true, exitCode: '-1978335189', command: CMD }, t);
    expect(v.text).toContain('-1978335189');
    expect(v.command).toBeUndefined();
  });

  it('has real English and German text for every key it uses', () => {
    for (const k of ['banner.wingetStarted', 'banner.wingetFallback']) {
      expect(en[k], k).toBeTruthy();
      expect(de[k], k).toBeTruthy();
      expect(de[k], k).not.toBe(en[k]);
    }
    expect(en['banner.wingetFallback']).toContain('{{code}}');
    expect(de['banner.wingetFallback']).toContain('{{code}}');
  });

  // Every language carries the note, and none still tells the user to wait for
  // winget or to run a command in a terminal.
  it('every bundle has the fallback note and none of the old terminal texts', () => {
    const dir = new URL('./i18n/bundles/', import.meta.url);
    for (const f of readdirSync(dir).filter((n) => n.endsWith('.json'))) {
      const b = JSON.parse(readFileSync(new URL(f, dir), 'utf8'));
      expect(b['banner.wingetFallback'], f).toContain('{{code}}');
      for (const gone of ['banner.wingetNotYet', 'banner.wingetManual', 'banner.wingetFailed', 'banner.wingetCopy']) {
        expect(b[gone], `${f} ${gone}`).toBeUndefined();
      }
    }
  });
});

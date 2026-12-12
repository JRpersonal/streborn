// downloadurl.js: which address the app-update notice may open as its manual
// download fallback. The update manifest names one (downloadUrl); only STR's
// own website and STR's own GitHub releases are accepted, over https. Anything
// else is ignored and the caller uses the latest-release page instead.

const RELEASES_PATH = '/JRpersonal/streborn/releases';

export function safeAppDownloadUrl(raw) {
  if (typeof raw !== 'string' || raw === '') return '';
  let u;
  try {
    u = new URL(raw);
  } catch {
    return '';
  }
  if (u.protocol !== 'https:' || u.username || u.password || u.port) return '';
  const host = u.hostname.toLowerCase();
  if (host === 'st-reborn.de' || host === 'www.st-reborn.de') return u.href;
  if (host === 'github.com' && (u.pathname === RELEASES_PATH || u.pathname.startsWith(RELEASES_PATH + '/'))) {
    return u.href;
  }
  return '';
}

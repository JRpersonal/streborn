// windowfront.js: whether the app window is in front, as a class on <html>.
//
// An app left open and idle kept the webview busy (#2227: on macOS the WebKit
// GPU process sat at 24 % and the page at 14 % with nothing happening). The
// cost was decoration, not work: the "new feature" dots on the tabs pulsed
// forever, and the now-playing line marqueed a long title forever. Both end by
// themselves now, and start again when the window comes to the front. Nobody
// watches either while another window is in front or the app is minimised, so
// while the window is in the background <html> carries `app-background` and
// style.css stops those animations (a scrolling title then shows its start).
// Spinners and busy markers keep running: they say that work is going on, and
// a frozen one would read as a hang.
//
// Two signals: the page's visibility (minimised, or hidden behind other
// windows) and the window's focus (another app in front). The window counts as
// in front until the first blur, so a runtime that never sends focus events
// animates exactly as before.

// inFront is the decision on its own, for the tests.
export function inFront({ visibility, focused }) {
  return visibility !== 'hidden' && focused !== false;
}

export const BACKGROUND_CLASS = 'app-background';

// trackWindowFront keeps the class in step with the window from now on.
export function trackWindowFront(doc = document, win = window) {
  let focused = true;
  const apply = () => {
    const front = inFront({ visibility: doc.visibilityState, focused });
    doc.documentElement.classList.toggle(BACKGROUND_CLASS, !front);
  };
  const toFront = () => {
    if (focused) return;
    focused = true;
    apply();
  };
  win.addEventListener('focus', toFront);
  win.addEventListener('blur', () => { focused = false; apply(); });
  // A press in the window means it is in front, even if a webview skipped
  // the focus event that should have come with it.
  win.addEventListener('pointerdown', toFront, true);
  win.addEventListener('keydown', toFront, true);
  doc.addEventListener('visibilitychange', apply);
  apply();
}

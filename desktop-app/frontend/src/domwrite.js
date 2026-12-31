// domwrite.js: write markup, text or a class into an element only when it
// changes.
//
// The status poll redraws the transport and mute buttons every few seconds
// with the same words and the same icon. Assigning innerHTML replaces the
// button's children even when the markup is identical, so the webview lays
// out and repaints them on every poll, and in the UI 2.0 player a
// MutationObserver (shell2/mount.js nameTransport) wakes up as well (#2227).
//
// setHTMLIfChanged remembers what it wrote and what the element serialised it
// to. It skips the write only when both still hold, so markup written by
// anyone else in between is always replaced.

const written = new WeakMap();

// setHTMLIfChanged sets el.innerHTML = html unless that is already what it
// shows; reports whether it wrote.
export function setHTMLIfChanged(el, html) {
  if (!el) return false;
  const last = written.get(el);
  if (last && last.html === html && el.innerHTML === last.serialised) return false;
  el.innerHTML = html;
  written.set(el, { html, serialised: el.innerHTML });
  return true;
}

// setTextIfChanged is the same for plain text: textContent replaces the text
// node, and wakes every observer, even for the words already there.
export function setTextIfChanged(el, text) {
  if (!el || el.textContent === text) return false;
  el.textContent = text;
  return true;
}

// setClassIfChanged switches a class. classList.add and remove write the class
// attribute, and report a mutation, even when the class is already as asked.
export function setClassIfChanged(el, name, on) {
  if (!el || el.classList.contains(name) === !!on) return false;
  el.classList.toggle(name, !!on);
  return true;
}

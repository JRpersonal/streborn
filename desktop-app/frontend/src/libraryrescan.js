// libraryrescan.js: one more search for music servers once the speakers are
// known.
//
// On a computer whose VPN or firewall blocks the search for music servers, the
// Library learns of them from the speakers (desktop-app/library_speakers.go).
// Opened before the first speaker search has ended there is nobody to ask, and
// the list stayed empty until the user pressed "Search again".
//
// lib says how the Library stands:
//   isOpen()    its view is on screen
//   isEmpty()   it lists no server
//   isTyping()  the user is entering a server's address, which a redraw loses
//   inFlight()  the running search as a promise, or null
//   scan()      starts a search

import { strBoxes } from './boxes.js';
import { answersWithoutSTR } from './boxstate.js';

// runningSpeakers counts the speakers in a search's answer that can say which
// music servers they know: ST Reborn runs on them and they are on. The one
// rescan must not be spent on a list of others.
export function runningSpeakers(list) {
  return strBoxes(list).filter((b) => !b.offline && !b.piSpeaker && !answersWithoutSTR(b)).length;
}

// typingIn: the user is at a text field of view, also one still empty, or has
// left a text in it.
export function typingIn(view, active) {
  const fields = [...(view?.querySelectorAll('input[type="text"]') || [])];
  return fields.some((i) => i === active || i.value.trim() !== '');
}

// firstSpeakersRescan returns the function to call after every speaker search
// with the number of running speakers found. It acts on the first search that found
// any, and never again: no timer and no repeats.
export function firstSpeakersRescan(lib) {
  let done = false;
  return async (found) => {
    if (done || !found) return false;
    done = true;
    if (!lib.isOpen()) return false; // opening it searches anyway
    // A search that began before the speakers were known is let finish: it may
    // find the servers by itself.
    const running = lib.inFlight();
    if (running) await running;
    if (!lib.isOpen() || !lib.isEmpty() || lib.isTyping() || lib.inFlight()) return false;
    await lib.scan();
    return true;
  };
}

// wirePopover with stand-in elements: vitest runs without a DOM on purpose
// (vitest.config.js), and the behaviour pinned here is only event wiring.
import { describe, it, expect, beforeAll, afterAll } from 'vitest';
import { wirePopover } from './popover.js';

function fakeEl(name, children = []) {
  const handlers = {};
  const attrs = {};
  const el = {
    name,
    hidden: false,
    id: '',
    children,
    addEventListener(type, fn) { (handlers[type] = handlers[type] || []).push(fn); },
    fire(type, ev = {}) { (handlers[type] || []).forEach((fn) => fn({ preventDefault() {}, stopPropagation() {}, ...ev })); },
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return Object.prototype.hasOwnProperty.call(attrs, k) ? attrs[k] : null; },
    hasAttribute(k) { return Object.prototype.hasOwnProperty.call(attrs, k); },
    contains(other) { return other === el || children.some((c) => c.contains(other)); },
    closest() { return null; },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    focus() {},
    classList: { contains: () => false },
  };
  return el;
}

let savedDocument;
beforeAll(() => {
  savedDocument = globalThis.document;
  globalThis.document = { addEventListener() {}, activeElement: null };
});
afterAll(() => {
  if (savedDocument === undefined) delete globalThis.document;
  else globalThis.document = savedDocument;
});

describe('popover focus', () => {
  const setup = () => {
    const row = fakeEl('row');
    const panel = fakeEl('panel', [row]);
    panel.hidden = true;
    const trigger = fakeEl('trigger');
    const outside = fakeEl('nav item');
    const pop = wirePopover(trigger, panel);
    pop.open();
    return { pop, panel, trigger, row, outside };
  };

  it('closes when keyboard focus tabs out of the panel', () => {
    const { pop, panel, row, outside } = setup();
    expect(pop.isOpen()).toBe(true);
    panel.fire('focusout', { target: row, relatedTarget: outside });
    expect(pop.isOpen()).toBe(false);
    expect(panel.hidden).toBe(true);
  });

  it('closes when focus leaves the trigger for something outside', () => {
    const { pop, trigger, outside } = setup();
    trigger.fire('focusout', { target: trigger, relatedTarget: outside });
    expect(pop.isOpen()).toBe(false);
  });

  it('stays open while focus moves inside, back to the trigger, or nowhere', () => {
    const { pop, panel, trigger, row } = setup();
    panel.fire('focusout', { target: row, relatedTarget: row });
    panel.fire('focusout', { target: row, relatedTarget: trigger });
    trigger.fire('focusout', { target: trigger, relatedTarget: row });
    // A repaint replacing the focused row, or the window losing focus.
    panel.fire('focusout', { target: row, relatedTarget: null });
    expect(pop.isOpen()).toBe(true);
  });

  it('closes on Tab from the last control, even with nothing after it in the page', () => {
    const first = fakeEl('first slider');
    const last = fakeEl('last slider');
    const panel = fakeEl('panel', [first, last]);
    panel.querySelectorAll = () => [first, last];
    panel.hidden = true;
    const pop = wirePopover(fakeEl('trigger'), panel);
    pop.open();
    panel.fire('keydown', { key: 'Tab', target: first });
    panel.fire('keydown', { key: 'Tab', shiftKey: true, target: last });
    expect(pop.isOpen()).toBe(true);
    panel.fire('keydown', { key: 'Tab', target: last });
    expect(pop.isOpen()).toBe(false);
  });
});

// Levels opens on its first speaker slider, not on the mute button in front
// of it (#2113): initialFocus names the control to take focus.
describe('popover initial focus', () => {
  const control = (name, kind) => {
    const el = fakeEl(name);
    el.focused = 0;
    el.focus = () => { el.focused++; };
    el.matches = (sel) => sel === kind;
    return el;
  };
  const panelWith = (items) => {
    const panel = fakeEl('panel', items);
    panel.hidden = true;
    panel.querySelectorAll = () => items;
    return panel;
  };

  it('focuses the first control without the option', () => {
    const mute = control('mute', 'button');
    const slider = control('slider', 'input[type=range]');
    wirePopover(fakeEl('trigger'), panelWith([mute, slider])).open();
    expect(mute.focused).toBe(1);
    expect(slider.focused).toBe(0);
  });

  it('focuses the first match of initialFocus', () => {
    const mute = control('mute', 'button');
    const slider = control('slider', 'input[type=range]');
    const second = control('slider 2', 'input[type=range]');
    wirePopover(fakeEl('trigger'), panelWith([mute, slider, second]), { initialFocus: 'input[type=range]' }).open();
    expect(slider.focused).toBe(1);
    expect(mute.focused).toBe(0);
    expect(second.focused).toBe(0);
  });

  it('falls back to the first control when nothing matches', () => {
    const mute = control('mute', 'button');
    wirePopover(fakeEl('trigger'), panelWith([mute]), { initialFocus: 'input[type=range]' }).open();
    expect(mute.focused).toBe(1);
  });
});

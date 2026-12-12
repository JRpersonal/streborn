// rangefill.js keeps a drawn slider track's filled part on the value (#1587).
// Node has no DOM, so the slider, the document, the input prototype and the
// observer are small fakes with just what the module touches.
import { describe, it, expect } from 'vitest';
import { fillOf, paintRange, installRangeFill } from './rangefill.js';

function slider({ value = '50', min = '0', max = '100', type = 'range' } = {}) {
  const props = {};
  return {
    nodeType: 1, tagName: 'INPUT', type, min, max, _value: value,
    style: { setProperty: (k, v) => { props[k] = v; } },
    fill: () => props['--fill'],
  };
}

// A prototype whose value setters behave like the engine's: they store.
function fakeProto() {
  const proto = {};
  Object.defineProperty(proto, 'value', { configurable: true, get() { return this._value; }, set(v) { this._value = String(v); } });
  Object.defineProperty(proto, 'valueAsNumber', { configurable: true, get() { return Number(this._value); }, set(v) { this._value = String(v); } });
  return proto;
}

function fakeDoc(children = []) {
  const listeners = {};
  const root = { nodeType: 1, tagName: 'HTML', querySelectorAll: () => children };
  return {
    documentElement: root,
    addEventListener: (type, fn) => { listeners[type] = fn; },
    fire: (type, target) => listeners[type]({ target }),
  };
}

function fakeObserver() {
  const made = [];
  class Obs {
    constructor(fn) { this.fn = fn; made.push(this); }
    observe(target, opts) { this.target = target; this.opts = opts; }
  }
  return { Obs, made };
}

describe('fillOf', () => {
  it('is the share of the travel left of the thumb', () => {
    expect(fillOf('0', '0', '100')).toBe(0);
    expect(fillOf('32', '0', '100')).toBe(0.32);
    expect(fillOf('100', '0', '100')).toBe(1);
    // The balance slider runs from -7 to 7.
    expect(fillOf('0', '-7', '7')).toBe(0.5);
    expect(fillOf('-7', '-7', '7')).toBe(0);
  });

  it('defaults to 0..100 like the engine, and stays inside 0..1', () => {
    expect(fillOf('25', '', '')).toBe(0.25);
    expect(fillOf('150', '0', '100')).toBe(1);
    expect(fillOf('-3', '0', '100')).toBe(0);
  });

  it('draws an empty track for a slider without a usable range or value', () => {
    expect(fillOf('5', '10', '10')).toBe(0);
    expect(fillOf('abc', '0', '100')).toBe(0);
  });
});

describe('paintRange', () => {
  it('writes --fill on a slider and leaves other inputs alone', () => {
    const s = slider({ value: '32' });
    s.value = '32';
    paintRange(s);
    expect(s.fill()).toBe('0.32');
    const text = slider({ type: 'text' });
    text.value = '32';
    paintRange(text);
    expect(text.fill()).toBeUndefined();
  });
});

describe('installRangeFill', () => {
  it('paints the sliders already there, follows input events, code and new markup', () => {
    const proto = fakeProto();
    const first = Object.setPrototypeOf(slider({ value: '10' }), proto);
    const doc = fakeDoc([first]);
    const { Obs, made } = fakeObserver();
    installRangeFill({ doc, proto, Observer: Obs });

    // Already on the page.
    expect(first.fill()).toBe('0.1');

    // A drag: the engine has set the value, then fires input.
    first._value = '60';
    doc.fire('input', first);
    expect(first.fill()).toBe('0.6');

    // Code sets the value (a volume poll), both ways.
    first.value = 25;
    expect(first.fill()).toBe('0.25');
    first.valueAsNumber = 75;
    expect(first.fill()).toBe('0.75');

    // Markup arrives: a slider on its own and one inside a container.
    expect(made).toHaveLength(1);
    expect(made[0].opts).toMatchObject({ childList: true, subtree: true, attributes: true });
    expect(made[0].opts.attributeFilter).toEqual(['value', 'min', 'max']);
    const added = Object.setPrototypeOf(slider({ value: '40' }), proto);
    const inner = Object.setPrototypeOf(slider({ value: '90' }), proto);
    const box = { nodeType: 1, tagName: 'DIV', querySelectorAll: () => [inner] };
    made[0].fn([{ type: 'childList', addedNodes: [added, box, { nodeType: 3 }] }]);
    expect(added.fill()).toBe('0.4');
    expect(inner.fill()).toBe('0.9');

    // The max attribute changes under a value that stays.
    added.max = '50';
    made[0].fn([{ type: 'attributes', target: added }]);
    expect(added.fill()).toBe('0.8');
  });

  it('wires everything once, even when called twice', () => {
    const proto = fakeProto();
    const doc = fakeDoc([]);
    const { Obs, made } = fakeObserver();
    installRangeFill({ doc, proto, Observer: Obs });
    const setter = Object.getOwnPropertyDescriptor(proto, 'value').set;
    installRangeFill({ doc, proto, Observer: Obs });
    expect(made).toHaveLength(1);
    expect(Object.getOwnPropertyDescriptor(proto, 'value').set).toBe(setter);
  });

  it('does nothing without a document (module import stays safe in Node)', () => {
    expect(() => installRangeFill({ doc: undefined })).not.toThrow();
  });
});

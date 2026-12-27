// helpers/contrast.mjs: measures the WCAG 2.1 contrast of everything the page
// shows right now, on the colours the browser computed: every text on what is
// painted behind it, every icon, and the edge of every control. Opacity of the
// element and its parents is mixed in, a gradient counts with its worst stop.
//
//   const rows = await measureContrast(page);
//   rows: [{ kind: 'text' | 'icon' | 'edge', what, text, ratio, fg, bg }]
//
// A control passes with either a border or a fill that stands out from what is
// around it. Range inputs and checkboxes are drawn by the browser and skipped.

export function measureContrast(page) {
  return page.evaluate(() => {
    const parse = (s) => {
      if (!s) return [0, 0, 0, 0];
      const n = (s.match(/-?[\d.]+(?:e-?\d+)?%?/g) || []).map((x) => (x.endsWith('%') ? parseFloat(x) / 100 : Number(x)));
      if (s.startsWith('color(srgb')) return [n[0] * 255, n[1] * 255, n[2] * 255, n.length > 3 ? n[3] : 1];
      if (s.startsWith('rgb')) return [n[0], n[1], n[2], s.startsWith('rgba') ? n[3] : 1];
      return [0, 0, 0, 0];
    };
    const over = (f, b, k = 1) => { const a = f[3] * k; return [0, 1, 2].map((i) => f[i] * a + b[i] * (1 - a)).concat(1); };
    const lum = (c) => {
      const [r, g, b] = c.map((v) => { const x = v / 255; return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4; });
      return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    };
    const ratio = (a, b) => { const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p); return (x + 0.05) / (y + 0.05); };
    const cs = (e) => getComputedStyle(e);
    // What is painted at the element: a list, one per gradient stop.
    const paint = (el) => {
      const chain = [];
      for (let e = el; e; e = e.parentElement) chain.unshift(e);
      let list = [[255, 255, 255, 1]];
      for (const e of chain) {
        const s = cs(e), c = parse(s.backgroundColor);
        if (c[3] > 0) list = list.map((b) => over(c, b));
        const stops = /gradient\(/.test(s.backgroundImage) ? s.backgroundImage.match(/(?:rgba?|color)\([^)]*\)/g) : null;
        if (stops && e.clientHeight > 20) list = stops.flatMap((g) => list.map((b) => over(parse(g), b)));
      }
      return list;
    };
    const alpha = (el) => { let a = 1; for (let e = el; e; e = e.parentElement) a *= Number(cs(e).opacity); return a; };
    const shown = (el) => {
      if (!el.isConnected || cs(el).visibility === 'hidden' || el.closest('.vh, [hidden]')) return false;
      const r = el.getBoundingClientRect();
      return r.width > 1 && r.height > 1 && alpha(el) > 0;
    };
    const hex = (c) => '#' + c.slice(0, 3).map((v) => Math.round(v).toString(16).padStart(2, '0')).join('');
    const name = (el) => {
      const own = el.id ? `#${el.id}` : el.tagName.toLowerCase() + [...el.classList].map((c) => `.${c}`).join('');
      const up = el.parentElement && el.parentElement.closest('[id]');
      return el.id || !up ? own : `#${up.id} ${own}`;
    };
    const out = [];
    const worst = (fg, bgs, k) => bgs.map((b) => { const f = over(fg, b, k); return { r: ratio(f, b), f, b }; }).sort((x, y) => x.r - y.r)[0];
    const add = (kind, el, m, text) => out.push({ kind, what: name(el), text: (text || '').trim().slice(0, 40), ratio: Math.round(m.r * 100) / 100, fg: hex(m.f), bg: hex(m.b), off: !!el.closest(':disabled, [aria-disabled="true"]') });

    const walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    const seen = new Set();
    while (walk.nextNode()) {
      const n = walk.currentNode, el = n.parentElement;
      if (!n.textContent.trim() || !el || /^(SCRIPT|STYLE|OPTION|TITLE|text)$/i.test(el.tagName) || !shown(el) || seen.has(el)) continue;
      seen.add(el);
      add('text', el, worst(parse(cs(el).color), paint(el), alpha(el)), n.textContent);
    }
    for (const svg of document.querySelectorAll('body svg')) {
      if (!shown(svg)) continue;
      const shape = [...svg.querySelectorAll('path, circle, line, rect, polyline')].find((s) => shown(s) || cs(s).stroke !== 'none');
      if (!shape) continue;
      const s = cs(shape), c = s.stroke !== 'none' ? s.stroke : s.fill;
      add('icon', svg.closest('button') || svg, worst(parse(c), paint(svg), alpha(shape)), svg.closest('button')?.getAttribute('aria-label'));
    }
    const SEL = 'button, select, input:not([type=range]):not([type=checkbox]):not([type=radio]), textarea, a.btn, [role="button"]';
    for (const el of document.querySelectorAll(SEL)) {
      if (!shown(el)) continue;
      const s = cs(el), around = paint(el.parentElement), fills = paint(el), a = alpha(el);
      let edge = ['Top', 'Bottom'].map((d) => [parseFloat(s[`border${d}Width`]), parse(s[`border${d}Color`])]).find(([w, c]) => w > 0 && c[3] > 0);
      if (!edge && /inset/.test(s.boxShadow)) edge = [2, parse(s.boxShadow)];
      if (el.querySelector(':scope > .seg')) continue; // measured below
      if (!edge && hex(fills[0]) === hex(around[0])) continue; // no frame: its text or icon is the control
      const byFill = around.map((b, i) => ({ r: ratio(fills[i % fills.length], b), f: fills[i % fills.length], b })).sort((x, y) => x.r - y.r)[0];
      const byEdge = edge ? worst(edge[1], around, a) : byFill;
      add('edge', el, byEdge.r >= byFill.r ? byEdge : byFill, el.getAttribute('aria-label') || el.textContent);
    }
    for (const el of document.querySelectorAll('button > .seg')) {
      if (shown(el)) add('edge', el, worst(parse(cs(el).borderTopColor), paint(el.parentElement), alpha(el)), el.textContent);
    }
    return out;
  });
}

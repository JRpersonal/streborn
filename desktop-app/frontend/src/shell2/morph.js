// shell2/morph.js: puts new markup into a container by changing only what
// differs, instead of replacing everything with innerHTML.
//
// The sidebar's speaker list repaints whenever a speaker's state changes
// (mount.js paintSpeakers). Replaced wholesale, every node under the pointer
// was a new one on each repaint, and the browser drops a native tooltip whose
// node goes away, or never shows the one it was about to show: pointing at a
// row's Wi-Fi symbol showed its tooltip only now and then (Jens, 2026-12-06).
// Patched in place, a node whose markup did not change stays the very same
// node, so its tooltip, its hover and a running animation stay too.
//
// The result is node for node what innerHTML would give, only without
// throwing the unchanged nodes away. Children are matched in order by their
// kind (tag, id and their first ui2- class, else their first class): a node
// that comes or goes between two others (the playing mark before a row's
// Wi-Fi symbol, a Play/Pause before its "+") is inserted or removed, and the
// nodes after it are kept. Rows (all the same kind) are matched by place.
// Event handlers on the container (delegation) are untouched; nothing here
// wires anything.

// morphHTML makes parent's children match html.
export function morphHTML(parent, html) {
  if (!parent) return;
  const tpl = parent.ownerDocument.createElement('template');
  tpl.innerHTML = html;
  morphChildren(parent, tpl.content);
}

// kindOf is what a node must share with its new markup to be kept.
function kindOf(n) {
  if (n.nodeType !== 1) return `#${n.nodeType}`;
  const cls = [...n.classList];
  const main = cls.find((c) => c.startsWith('ui2-')) || cls[0] || '';
  return `${n.namespaceURI}|${n.nodeName}|${n.getAttribute('id') || ''}|${main}`;
}

function morphChildren(from, to) {
  const want = [...to.childNodes];
  let cur = from.firstChild;
  for (const n of want) {
    const kind = kindOf(n);
    // The next old node of the same kind, if one is left.
    let match = cur;
    while (match && kindOf(match) !== kind) match = match.nextSibling;
    if (!match) {
      // A node that is new here: in before the rest, which stays.
      from.insertBefore(n, cur);
      continue;
    }
    // Old nodes before the match are gone from the markup.
    while (cur !== match) {
      const next = cur.nextSibling;
      from.removeChild(cur);
      cur = next;
    }
    morphNode(cur, n);
    cur = cur.nextSibling;
  }
  while (cur) {
    const next = cur.nextSibling;
    from.removeChild(cur);
    cur = next;
  }
}

function morphNode(a, b) {
  if (a.nodeType !== 1) {
    if (a.nodeValue !== b.nodeValue) a.nodeValue = b.nodeValue;
    return;
  }
  for (const at of [...a.attributes]) {
    if (!b.hasAttribute(at.name)) a.removeAttribute(at.name);
  }
  for (const at of [...b.attributes]) {
    if (a.getAttribute(at.name) !== at.value) a.setAttribute(at.name, at.value);
  }
  // A field holds what was typed in its value, not in the attribute: a new
  // field from innerHTML would start from the markup, so this one does too.
  if ((a.nodeName === 'INPUT' || a.nodeName === 'TEXTAREA') && a.value !== b.value) a.value = b.value;
  morphChildren(a, b);
}

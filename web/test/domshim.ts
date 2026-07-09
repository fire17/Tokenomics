// Minimal DOM shim for node-side preact RENDER tests (VAL-SPA-LOADERR-001).
// Import this module FIRST — ESM evaluation order guarantees the globals exist
// before preact (or any view module) evaluates. It implements exactly the DOM
// surface the vendored preact.module.js touches (createElement/NS, text nodes,
// insertBefore/removeChild, attributes, listeners, style) — no layout, no CSS.
// ponytail: a ~100-line shim instead of a vendored jsdom; extend it only when a
// new preact version demands a new API.

export class DomNode {
  parentNode: DomElement | null = null;
  get nextSibling(): DomNode | null {
    if (!this.parentNode) return null;
    const sib = this.parentNode.childNodes;
    return sib[sib.indexOf(this) + 1] || null;
  }
}

export class DomText extends DomNode {
  data: string;
  constructor(data: string) {
    super();
    this.data = String(data);
  }
}

type Listener = (e: unknown) => void;

export class DomElement extends DomNode {
  localName: string;
  childNodes: DomNode[] = [];
  attributes: Record<string, string> = {};
  listeners: Record<string, Listener> = {};
  style = {
    cssText: '',
    setProperty(_k: string, _v: string): void {},
    removeProperty(_k: string): void {},
  };
  // Preact assigns some props directly (checked with `name in dom`); a class
  // instance has none of them, so everything routes through setAttribute —
  // which is exactly what the query helpers below read.
  constructor(localName: string) {
    super();
    this.localName = localName;
  }
  get firstChild(): DomNode | null {
    return this.childNodes[0] || null;
  }
  insertBefore(node: DomNode, ref: DomNode | null): DomNode {
    if (node.parentNode) node.parentNode.removeChild(node);
    const i = ref ? this.childNodes.indexOf(ref) : -1;
    if (i >= 0) this.childNodes.splice(i, 0, node);
    else this.childNodes.push(node);
    node.parentNode = this;
    return node;
  }
  appendChild(node: DomNode): DomNode {
    return this.insertBefore(node, null);
  }
  removeChild(node: DomNode): DomNode {
    const i = this.childNodes.indexOf(node);
    if (i >= 0) this.childNodes.splice(i, 1);
    node.parentNode = null;
    return node;
  }
  remove(): void {
    this.parentNode?.removeChild(this);
  }
  setAttribute(k: string, v: string): void {
    this.attributes[k] = String(v);
  }
  removeAttribute(k: string): void {
    delete this.attributes[k];
  }
  addEventListener(type: string, fn: Listener): void {
    this.listeners[type] = fn;
  }
  removeEventListener(type: string): void {
    delete this.listeners[type];
  }
  // Focus surface for a11y.ts useFocusTrap (VAL-SPA-CONFIRM-001): focus() tracks
  // document.activeElement; offsetParent is "visible" whenever mounted;
  // querySelectorAll supports only the trap's FOCUSABLE query (extend on demand).
  focus(): void {
    documentShim.activeElement = this;
  }
  get offsetParent(): DomElement | null {
    return this.parentNode;
  }
  querySelectorAll(_sel: string): DomElement[] {
    const tags = ['a', 'button', 'textarea', 'input', 'select'];
    return findAll(this, (el) => {
      if ('disabled' in el.attributes) return false;
      if (tags.includes(el.localName)) return el.localName !== 'a' || 'href' in el.attributes;
      return 'tabindex' in el.attributes && el.attributes['tabindex'] !== '-1';
    });
  }
  dispatch(type: string, extra: Record<string, unknown> = {}): void {
    // Preact registers 'Click' (capitalized) here because it only lowercases
    // event names when the matching on<event> property exists on the node —
    // resolve the stored key case-insensitively and dispatch under ITS casing,
    // since eventProxy re-resolves the handler via `this.l[event.type + false]`.
    const key =
      Object.keys(this.listeners).find((k) => k.toLowerCase() === type.toLowerCase()) || type;
    // The proxy also drops events stamped at-or-before the handler's attach
    // time (its same-tick replay guard) → stamp the event 1ms in the future.
    this.listeners[key]?.call(this, {
      type: key,
      t: Date.now() + 1,
      target: this,
      preventDefault() {},
      stopPropagation() {},
      ...extra,
    });
  }
}

const documentShim = {
  activeElement: null as DomElement | null,
  createElement: (type: string) => new DomElement(type),
  createElementNS: (_ns: string, type: string) => new DomElement(type),
  createTextNode: (data: string) => new DomText(data),
  getElementById: (_id: string) => null,
  addEventListener() {},
  removeEventListener() {},
};

const windowShim = {
  location: { pathname: '/', href: 'https://spa.test/' },
  history: { pushState() {} },
  addEventListener() {},
  removeEventListener() {},
  confirm: () => true,
  reload() {},
};

const g = globalThis as Record<string, unknown>;
g.document = documentShim;
g.window = windowShim;
if (!g.requestAnimationFrame) g.requestAnimationFrame = (cb: () => void) => setTimeout(cb, 0);
if (!g.cancelAnimationFrame) g.cancelAnimationFrame = (id: unknown) => clearTimeout(id as number);
if (!g.CSS) g.CSS = { supports: () => true };

// ---- query helpers over the shim tree -------------------------------------

export function findAll(root: DomNode, pred: (el: DomElement) => boolean): DomElement[] {
  const out: DomElement[] = [];
  const walk = (n: DomNode): void => {
    if (n instanceof DomElement) {
      if (pred(n)) out.push(n);
      n.childNodes.forEach(walk);
    }
  };
  walk(root);
  return out;
}

export function byAttr(root: DomNode, name: string): DomElement | null {
  return findAll(root, (el) => name in el.attributes)[0] || null;
}

export function textContent(n: DomNode): string {
  if (n instanceof DomText) return n.data;
  if (n instanceof DomElement) return n.childNodes.map(textContent).join('');
  return '';
}

/** flush lets preact's deferred effects/rerenders run (rAF is setTimeout 0 here). */
export function flush(ms = 20): Promise<void> {
  return new Promise((r) => setTimeout(r, ms));
}

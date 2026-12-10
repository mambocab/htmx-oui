// Page script that counts global subscriptions (window and document listeners, observers), so
// leaks after unmount can be compared: window.__liveSummary() lists those still alive.
export const instrument = `(() => {
  const live = window.__live = new Map();
  const key = (t, type, fn, cap) => t === window ? "window:" + type : t === document ? "document:" + type : null;
  for (const T of [window, document]) {
    const add = T.addEventListener.bind(T), rem = T.removeEventListener.bind(T);
    const reg = new Map();
    T.addEventListener = (type, fn, opts) => {
      const k = key(T, type); const cap = !!(opts === true || (opts && opts.capture));
      const id = k + (cap ? ":cap" : "");
      if (!reg.has(fn)) reg.set(fn, new Set());
      if (!reg.get(fn).has(id)) { reg.get(fn).add(id); live.set(id, (live.get(id) || 0) + 1); }
      return add(type, fn, opts);
    };
    T.removeEventListener = (type, fn, opts) => {
      const k = key(T, type); const cap = !!(opts === true || (opts && opts.capture));
      const id = k + (cap ? ":cap" : "");
      if (reg.get(fn)?.delete(id)) live.set(id, live.get(id) - 1);
      return rem(type, fn, opts);
    };
  }
  for (const name of ["ResizeObserver", "MutationObserver", "IntersectionObserver"]) {
    const O = window[name];
    window[name] = class extends O {
      constructor(cb) { super(cb); this.__n = 0; }
      observe(...a) { if (!this.__n++) live.set(name, (live.get(name) || 0) + 1); return super.observe(...a); }
      disconnect() { if (this.__n) { this.__n = 0; live.set(name, live.get(name) - 1); } return super.disconnect(); }
    };
  }
  // The renderers' own document listeners (React's selectionchange, runtime.js's enter/leave) are not counted.
  window.__liveSummary = () => [...live].filter(([k, v]) => v && !/^(window|document):(load|DOMContentLoaded|error|unhandledrejection)$/.test(k) && !/^document:(selectionchange|mouseover|mouseout|pointerover|pointerout)$/.test(k)).map(([k, v]) => k + "=" + v).sort().join(" ");
})();`;

// charts.js entry: mounts every `[data-oui-island="chart"]` placeholder the Go
// renderer emits (see README.md for the contract).
import { genuiCharts } from "./genui/charts.jsx";
import { createElement, createRoot } from "./lib/runtime.js";

const roots = new Map();

function readProps(el) {
  try {
    return JSON.parse(el.getAttribute("data-oui-props") || "{}") || {};
  } catch {
    return {};
  }
}

// The genui wrapper is rendered as a component so a later props update
// re-renders the same tree (hover state, springs and the legend survive).
function Island({ name, props, loading }) {
  const fn = genuiCharts[name];
  return fn ? fn(props, loading) : null;
}

function render(el) {
  const name = el.getAttribute("data-oui-chart");
  const raw = el.getAttribute("data-oui-props") || "";
  const loading = el.hasAttribute("data-oui-loading");
  let st = roots.get(el);
  if (st && st.raw === raw && st.name === name && st.loading === loading) return;
  if (st && st.name !== name) {
    st.root.unmount();
    st = null;
  }
  if (!st) {
    st = { root: createRoot(el) };
    roots.set(el, st);
  }
  Object.assign(st, { name, raw, loading });
  st.root.render(createElement(Island, { name, props: readProps(el), loading }));
}

function unmount(el) {
  const st = roots.get(el);
  if (!st) return;
  roots.delete(el);
  st.root.unmount();
}

function init(el) {
  if (el.__ouiChart) return render(el);
  el.__ouiChart = true;
  // oui.js keeps morphs out of islands; it copies the new data-oui-* attributes
  // onto the live node and fires this event instead.
  el.addEventListener("oui:island-update", () => render(el));
  render(el);
}

// A chart whose island left the page unmounts, releasing its observers and document
// listeners. idiomorph may move a node (remove, then insert), so check after the mutation
// settles.
new MutationObserver((records) => {
  if (!roots.size || !records.some((r) => r.removedNodes.length)) return;
  queueMicrotask(() => {
    for (const el of [...roots.keys()]) if (!el.isConnected) unmount(el);
  });
}).observe(document.documentElement, { childList: true, subtree: true });

if (window.OUI && window.OUI.behavior) {
  window.OUI.behavior('[data-oui-island="chart"]', init);
} else {
  const scan = () => document.querySelectorAll('[data-oui-island="chart"]').forEach(init);
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", scan);
  else scan();
}
window.OUICharts = { mount: init, unmount };

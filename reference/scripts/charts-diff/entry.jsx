// Differential-test entry: the same genui chart wrappers and the same Island
// component as charts-src/index.js, rendered through "oui-diff-root" (React's
// createRoot or runtime.js's adopting createRoot, chosen at build time).
// The chart component also gets an onClick that logs its arguments, so emitted
// callbacks can be compared too.
import { genuiCharts } from "../../../assets/js/charts-src/genui/charts.jsx";
import { createElement } from "../../../assets/js/charts-src/lib/react.js";
import { impl, makeRoot } from "oui-diff-root";
import { units } from "./units.jsx";

const log = [];
const ser = (v, depth = 0) => {
  if (v == null || typeof v !== "object") return typeof v === "function" ? "<fn>" : v;
  if (typeof Event !== "undefined" && (v instanceof Event || v.nativeEvent)) return "<event " + v.type + ">";
  if (typeof Node !== "undefined" && v instanceof Node) return "<node " + v.nodeName + ">";
  if (depth > 4) return "<deep>";
  if (Array.isArray(v)) return v.map((x) => ser(x, depth + 1));
  const o = {};
  for (const k of Object.keys(v).sort()) o[k] = ser(v[k], depth + 1);
  return o;
};
const onClick = (...args) => log.push({ cb: "onClick", args: ser(args) });

function Island({ name, props, loading }) {
  const fn = genuiCharts[name];
  const out = fn ? fn(props, loading) : null;
  if (out && typeof out.type === "function" && out.props && !("onClick" in out.props))
    return createElement(out.type, { ...out.props, onClick });
  return out;
}

let root = null;
let container = null;
window.__diff = {
  impl,
  log,
  mount(c, name, props, loading = false, sync = false) {
    container = c;
    root = makeRoot(c);
    root.render(createElement(Island, { name, props, loading }), sync);
  },
  update(name, props, loading = false, sync = false) {
    root.render(createElement(Island, { name, props, loading }), sync);
  },
  unmount() {
    root.unmount();
    root = null;
  },
  // Hook-semantics unit cases: each returns a trace of what ran, in order.
  units,
  wrap: (v) => createElement("div", { className: "u" }, v),
  makeRoot,
  get container() {
    return container;
  },
};

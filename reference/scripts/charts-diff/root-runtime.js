// The runtime side's root, as charts-src/index.js uses it: the server-emitted
// placeholder inside the container is adopted as the chart's root element.
import { createRoot, flushSync } from "../../../assets/js/charts-src/lib/runtime.js";

export const impl = "runtime";
export function makeRoot(container) {
  const el = document.createElement("div");
  el.setAttribute("data-oui-island", "chart");
  container.appendChild(el);
  const root = createRoot(el);
  return {
    render(vnode, sync) {
      if (sync) flushSync(() => root.render(vnode));
      else root.render(vnode);
    },
    unmount() {
      root.unmount();
      el.remove();
    },
  };
}

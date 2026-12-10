// The React side's root: React renders into the container (the chart root is its child).
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";

export const impl = "react";
export function makeRoot(container) {
  const root = createRoot(container);
  return {
    render(vnode, sync) {
      if (sync) flushSync(() => root.render(vnode));
      else root.render(vnode);
    },
    unmount() {
      root.unmount();
    },
  };
}

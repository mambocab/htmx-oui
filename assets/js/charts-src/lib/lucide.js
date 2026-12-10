// The four lucide-react 0.562.0 icons the charts use, with lucide's own
// element shape (defaultAttributes, merged class list, aria-hidden).
import { createElement, forwardRef } from "./runtime.js";

const mergeClasses = (...classes) =>
  classes
    .filter((c, i, a) => Boolean(c) && c.trim() !== "" && a.indexOf(c) === i)
    .join(" ")
    .trim();

const hasA11yProp = (props) => {
  for (const prop in props) {
    if (prop.startsWith("aria-") || prop === "role" || prop === "title") return true;
  }
  return false;
};

function createLucideIcon(iconName, iconNode) {
  return forwardRef(
    ({ className, color = "currentColor", size = 24, strokeWidth = 2, children, ...rest }, ref) =>
      createElement(
        "svg",
        {
          ref,
          xmlns: "http://www.w3.org/2000/svg",
          width: size,
          height: size,
          viewBox: "0 0 24 24",
          fill: "none",
          stroke: color,
          strokeWidth,
          strokeLinecap: "round",
          strokeLinejoin: "round",
          className: mergeClasses(
            "lucide",
            mergeClasses(`lucide-${iconName}`, `lucide-${iconName}`, className),
          ),
          ...(!children && !hasA11yProp(rest) && { "aria-hidden": "true" }),
          ...rest,
        },
        ...iconNode.map(([tag, attrs]) => createElement(tag, attrs)),
        ...(Array.isArray(children) ? children : [children]),
      ),
  );
}

export const ChevronDown = createLucideIcon("chevron-down", [
  ["path", { d: "m6 9 6 6 6-6", key: "qrunsl" }],
]);
export const ChevronUp = createLucideIcon("chevron-up", [
  ["path", { d: "m18 15-6-6-6 6", key: "153udz" }],
]);
export const ChevronLeft = createLucideIcon("chevron-left", [
  ["path", { d: "m15 18-6-6 6-6", key: "1wnfg3" }],
]);
export const ChevronRight = createLucideIcon("chevron-right", [
  ["path", { d: "m9 18 6-6-6-6", key: "mthhwq" }],
]);
export { ChevronDown as ChevronDownIcon, ChevronUp as ChevronUpIcon };

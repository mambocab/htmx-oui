// "@radix-ui/react-slot": merge the slot's props onto its single child element.
import { createElement, forwardRef, useCallback } from "./runtime.js";

export function concatAriaDescribedby(...values) {
  const ids = new Set();
  for (const value of values) {
    if (typeof value !== "string") continue;
    for (const id of String(value).trim().split(/\s+/)) if (id) ids.add(id);
  }
  return ids.size > 0 ? Array.from(ids).join(" ") : undefined;
}

export function mergeProps(slotProps, childProps) {
  const overrideProps = { ...childProps };
  for (const propName in childProps) {
    const slotPropValue = slotProps[propName];
    const childPropValue = childProps[propName];
    if (/^on[A-Z]/.test(propName)) {
      if (slotPropValue && childPropValue) {
        overrideProps[propName] = (...args) => {
          const result = childPropValue(...args);
          slotPropValue(...args);
          return result;
        };
      } else if (slotPropValue) {
        overrideProps[propName] = slotPropValue;
      }
    } else if (propName === "style") {
      overrideProps[propName] = { ...slotPropValue, ...childPropValue };
    } else if (propName === "className") {
      overrideProps[propName] = [slotPropValue, childPropValue].filter(Boolean).join(" ");
    } else if (propName === "aria-describedby") {
      overrideProps[propName] = concatAriaDescribedby(childPropValue, slotPropValue);
    }
  }
  return { ...slotProps, ...overrideProps };
}

const composeRefs =
  (...refs) =>
  (node) => {
    for (const ref of refs) {
      if (typeof ref === "function") ref(node);
      else if (ref) ref.current = node;
    }
  };

export const Slottable = (props) => props.children;

const isElement = (c) => c && typeof c === "object" && "type" in c && "props" in c;

export const Slot = forwardRef(function Slot(props, forwardedRef) {
  const { children, ...slotProps } = props;
  let target = null;
  let newChildren = null;
  const list = Array.isArray(children) ? children : [children];
  const slottable = list.find((c) => isElement(c) && c.type === Slottable);
  if (slottable) {
    target = slottable.props.children;
    newChildren = list.map((c) => (c === slottable ? target?.props?.children : c));
  } else if (isElement(children)) {
    target = children;
  }
  const childRef = isElement(target) ? target.ref || target.props.ref : undefined;
  // useComposedRefs: a stable callback while the refs are unchanged.
  const composed = useCallback(composeRefs(forwardedRef, childRef), [forwardedRef, childRef]);
  if (!isElement(target)) return children;
  const merged = mergeProps(slotProps, target.props);
  merged.ref = forwardedRef ? composed : childRef;
  if (newChildren) merged.children = newChildren;
  return createElement(target.type, { ...merged, key: target.key ?? undefined });
});

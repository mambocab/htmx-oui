// "@floating-ui/react-dom" for the chart tooltip and the label tooltip: the
// library's useFloating hook (same update timing and floatingStyles) over the
// real @floating-ui/dom positioning code.
import { computePosition } from "@floating-ui/dom";
import { flushSync, useCallback, useLayoutEffect, useMemo, useRef, useState } from "./runtime.js";

export { autoUpdate, flip, hide, limitShift, offset, shift, size } from "@floating-ui/dom";

// Fork of `fast-deep-equal` that only does the comparisons needed and compares
// functions (as @floating-ui/react-dom does).
function deepEqual(a, b) {
  if (a === b) return true;
  if (typeof a !== typeof b) return false;
  if (typeof a === "function" && a.toString() === b.toString()) return true;
  if (a && b && typeof a === "object") {
    if (Array.isArray(a)) {
      if (a.length !== b.length) return false;
      for (let i = a.length; i-- !== 0; ) if (!deepEqual(a[i], b[i])) return false;
      return true;
    }
    const keys = Object.keys(a);
    if (keys.length !== Object.keys(b).length) return false;
    for (const k of keys) if (!{}.hasOwnProperty.call(b, k)) return false;
    for (const k of keys) if (!deepEqual(a[k], b[k])) return false;
    return true;
  }
  return a !== a && b !== b;
}

function getDPR(element) {
  return (element.ownerDocument.defaultView || window).devicePixelRatio || 1;
}

function roundByDPR(element, value) {
  const dpr = getDPR(element);
  return Math.round(value * dpr) / dpr;
}

function useLatestRef(value) {
  const ref = useRef(value);
  useLayoutEffect(() => {
    ref.current = value;
  });
  return ref;
}

export function useFloating(options = {}) {
  const {
    placement = "bottom",
    strategy = "absolute",
    middleware = [],
    elements: { reference: externalReference, floating: externalFloating } = {},
    transform = true,
    whileElementsMounted,
    open,
  } = options;
  const [data, setData] = useState({
    x: 0,
    y: 0,
    strategy,
    placement,
    middlewareData: {},
    isPositioned: false,
  });
  const [latestMiddleware, setLatestMiddleware] = useState(middleware);
  if (!deepEqual(latestMiddleware, middleware)) setLatestMiddleware(middleware);

  const [_reference, _setReference] = useState(null);
  const [_floating, _setFloating] = useState(null);
  const setReference = useCallback((node) => {
    if (node !== referenceRef.current) {
      referenceRef.current = node;
      _setReference(node);
    }
  }, []);
  const setFloating = useCallback((node) => {
    if (node !== floatingRef.current) {
      floatingRef.current = node;
      _setFloating(node);
    }
  }, []);
  const referenceEl = externalReference || _reference;
  const floatingEl = externalFloating || _floating;
  const referenceRef = useRef(null);
  const floatingRef = useRef(null);
  const dataRef = useRef(data);
  const hasWhileElementsMounted = whileElementsMounted != null;
  const whileElementsMountedRef = useLatestRef(whileElementsMounted);
  const openRef = useLatestRef(open);

  const update = useCallback(() => {
    if (!referenceRef.current || !floatingRef.current) return;
    computePosition(referenceRef.current, floatingRef.current, {
      placement,
      strategy,
      middleware: latestMiddleware,
    }).then((d) => {
      const fullData = { ...d, isPositioned: openRef.current !== false };
      if (isMountedRef.current && !deepEqual(dataRef.current, fullData)) {
        dataRef.current = fullData;
        flushSync(() => setData(fullData));
      }
    });
  }, [latestMiddleware, placement, strategy, openRef]);

  useLayoutEffect(() => {
    if (open === false && dataRef.current.isPositioned) {
      dataRef.current.isPositioned = false;
      setData((d) => ({ ...d, isPositioned: false }));
    }
  }, [open]);

  const isMountedRef = useRef(false);
  useLayoutEffect(() => {
    isMountedRef.current = true;
    return () => {
      isMountedRef.current = false;
    };
  }, []);

  useLayoutEffect(() => {
    if (referenceEl) referenceRef.current = referenceEl;
    if (floatingEl) floatingRef.current = floatingEl;
    if (referenceEl && floatingEl) {
      if (whileElementsMountedRef.current) {
        return whileElementsMountedRef.current(referenceEl, floatingEl, update);
      }
      update();
    }
  }, [referenceEl, floatingEl, update, whileElementsMountedRef, hasWhileElementsMounted]);

  const refs = useMemo(
    () => ({ reference: referenceRef, floating: floatingRef, setReference, setFloating }),
    [setReference, setFloating],
  );
  const elements = useMemo(
    () => ({ reference: referenceEl, floating: floatingEl }),
    [referenceEl, floatingEl],
  );
  const floatingStyles = useMemo(() => {
    const initialStyles = { position: strategy, left: 0, top: 0 };
    if (!elements.floating) return initialStyles;
    const x = roundByDPR(elements.floating, data.x);
    const y = roundByDPR(elements.floating, data.y);
    if (transform) {
      return {
        ...initialStyles,
        transform: "translate(" + x + "px, " + y + "px)",
        ...(getDPR(elements.floating) >= 1.5 && { willChange: "transform" }),
      };
    }
    return { position: strategy, left: x, top: y };
  }, [strategy, transform, elements.floating, data.x, data.y]);

  return useMemo(
    () => ({ ...data, update, refs, elements, floatingStyles }),
    [data, update, refs, elements, floatingStyles],
  );
}

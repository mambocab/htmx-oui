// "@radix-ui/react-tooltip" (1.x) for LabelTooltip: Provider / Root / Trigger
// (asChild) / Portal / Content with Radix's open-delay protocol, its hoverable
// grace area, its Popper positioning (@floating-ui, strategy fixed) and its DOM:
// the trigger child gains data-state / aria-describedby /
// data-radix-popper-side|align; the content is a
// `div[data-radix-popper-content-wrapper]` holding the styled content div.
import { autoUpdate, flip, limitShift, offset, shift, size, useFloating } from "./floating.js";
import { Slot, concatAriaDescribedby } from "./radix-slot.js";
import {
  createContext,
  createElement,
  createPortal,
  forwardRef,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "./runtime.js";

const TOOLTIP_OPEN = "tooltip.open";
const ProviderContext = createContext(null);
const TooltipContext = createContext(null);

const composeEventHandlers = (original, ours) => (event) => {
  original?.(event);
  if (!event.defaultPrevented) ours(event);
};

function useComposedRefs(...refs) {
  // eslint-disable-next-line react-hooks/exhaustive-deps
  return useCallback((node) => {
    for (const ref of refs) {
      if (typeof ref === "function") ref(node);
      else if (ref) ref.current = node;
    }
  }, refs);
}

export function Provider(props) {
  const {
    delayDuration = 700,
    skipDelayDuration = 300,
    disableHoverableContent = false,
    children,
  } = props;
  const isOpenDelayedRef = useRef(true);
  const isPointerInTransitRef = useRef(false);
  const skipDelayTimerRef = useRef(0);
  useEffect(() => {
    const skipDelayTimer = skipDelayTimerRef.current;
    return () => window.clearTimeout(skipDelayTimer);
  }, []);
  const onOpen = useCallback(() => {
    if (skipDelayDuration <= 0) return;
    window.clearTimeout(skipDelayTimerRef.current);
    isOpenDelayedRef.current = false;
  }, [skipDelayDuration]);
  const onClose = useCallback(() => {
    if (skipDelayDuration <= 0) return;
    window.clearTimeout(skipDelayTimerRef.current);
    skipDelayTimerRef.current = window.setTimeout(
      () => (isOpenDelayedRef.current = true),
      skipDelayDuration,
    );
  }, [skipDelayDuration]);
  const onPointerInTransitChange = useCallback((inTransit) => {
    isPointerInTransitRef.current = inTransit;
  }, []);
  const value = useMemo(
    () => ({
      isOpenDelayedRef,
      delayDuration,
      onOpen,
      onClose,
      isPointerInTransitRef,
      onPointerInTransitChange,
      disableHoverableContent,
    }),
    [delayDuration, onOpen, onClose, onPointerInTransitChange, disableHoverableContent],
  );
  return createElement(ProviderContext.Provider, { value }, children);
}

export function Root(props) {
  const {
    children,
    open: openProp,
    defaultOpen,
    onOpenChange,
    delayDuration: delayDurationProp,
  } = props;
  const providerContext = useContext(ProviderContext);
  const [trigger, setTrigger] = useState(null);
  const [contentIdState, setContentId] = useState(undefined);
  const generatedContentId = "radix-" + useId();
  const openTimerRef = useRef(0);
  const disableHoverableContent =
    props.disableHoverableContent ?? providerContext.disableHoverableContent;
  const delayDuration = delayDurationProp ?? providerContext.delayDuration;
  const wasOpenDelayedRef = useRef(false);
  // Popper context: the anchor element and the placement the content landed on.
  const [anchor, setAnchor] = useState(null);
  const [placementState, setPlacementState] = useState(undefined);

  // useControllableState
  const [uncontrolledOpen, setUncontrolledOpen] = useState(defaultOpen ?? false);
  const isControlled = openProp !== undefined;
  const open = isControlled ? openProp : uncontrolledOpen;
  const openRef = useRef(open);
  openRef.current = open;
  const setOpen = useCallback(
    (next) => {
      if (next === openRef.current) return;
      if (next) {
        providerContext.onOpen();
        document.dispatchEvent(new CustomEvent(TOOLTIP_OPEN));
      } else {
        providerContext.onClose();
      }
      if (!isControlled) setUncontrolledOpen(next);
      onOpenChange?.(next);
    },
    [providerContext, isControlled, onOpenChange],
  );

  const stateAttribute = useMemo(
    () => (open ? (wasOpenDelayedRef.current ? "delayed-open" : "instant-open") : "closed"),
    [open],
  );
  const handleOpen = useCallback(() => {
    window.clearTimeout(openTimerRef.current);
    openTimerRef.current = 0;
    wasOpenDelayedRef.current = false;
    setOpen(true);
  }, [setOpen]);
  const handleClose = useCallback(() => {
    window.clearTimeout(openTimerRef.current);
    openTimerRef.current = 0;
    setOpen(false);
  }, [setOpen]);
  const handleDelayedOpen = useCallback(() => {
    window.clearTimeout(openTimerRef.current);
    openTimerRef.current = window.setTimeout(() => {
      wasOpenDelayedRef.current = true;
      setOpen(true);
      openTimerRef.current = 0;
    }, delayDuration);
  }, [delayDuration, setOpen]);
  useEffect(
    () => () => {
      if (openTimerRef.current) {
        window.clearTimeout(openTimerRef.current);
        openTimerRef.current = 0;
      }
    },
    [],
  );

  const onTriggerEnter = useCallback(() => {
    if (providerContext.isOpenDelayedRef.current) handleDelayedOpen();
    else handleOpen();
  }, [providerContext.isOpenDelayedRef, handleDelayedOpen, handleOpen]);
  const onTriggerLeave = useCallback(() => {
    if (disableHoverableContent) {
      handleClose();
    } else {
      window.clearTimeout(openTimerRef.current);
      openTimerRef.current = 0;
    }
  }, [handleClose, disableHoverableContent]);

  const value = {
    contentId: contentIdState ?? generatedContentId,
    setContentId,
    open,
    stateAttribute,
    trigger,
    onTriggerChange: setTrigger,
    onTriggerEnter,
    onTriggerLeave,
    onOpen: handleOpen,
    onClose: handleClose,
    disableHoverableContent,
    anchor,
    onAnchorChange: setAnchor,
    placementState,
    setPlacementState,
  };
  return createElement(TooltipContext.Provider, { value }, children);
}

export const Trigger = forwardRef(function TooltipTrigger(props, forwardedRef) {
  const { "aria-describedby": ariaDescribedby, asChild, ...triggerProps } = props;
  void asChild;
  const context = useContext(TooltipContext);
  const providerContext = useContext(ProviderContext);
  const ref = useRef(null);
  const onAnchorChange = context.onAnchorChange;
  const anchorRef = useCallback(
    (node) => {
      if (node) onAnchorChange(node);
    },
    [onAnchorChange],
  );
  const composedRefs = useComposedRefs(forwardedRef, ref, context.onTriggerChange, anchorRef);
  const isPointerDownRef = useRef(false);
  const hasPointerMoveOpenedRef = useRef(false);
  const handlePointerUp = useCallback(() => (isPointerDownRef.current = false), []);
  useEffect(
    () => () => document.removeEventListener("pointerup", handlePointerUp),
    [handlePointerUp],
  );
  const [placedSide, placedAlign] = context.placementState
    ? getSideAndAlignFromPlacement(context.placementState)
    : [];
  return createElement(Slot, {
    "data-radix-popper-side": placedSide,
    "data-radix-popper-align": placedAlign,
    "aria-describedby": context.open
      ? concatAriaDescribedby(ariaDescribedby, context.contentId)
      : ariaDescribedby,
    "data-state": context.stateAttribute,
    ...triggerProps,
    ref: composedRefs,
    onPointerMove: composeEventHandlers(props.onPointerMove, (event) => {
      if (event.pointerType === "touch") return;
      if (!hasPointerMoveOpenedRef.current && !providerContext.isPointerInTransitRef.current) {
        context.onTriggerEnter();
        hasPointerMoveOpenedRef.current = true;
      }
    }),
    onPointerLeave: composeEventHandlers(props.onPointerLeave, () => {
      context.onTriggerLeave();
      hasPointerMoveOpenedRef.current = false;
    }),
    onPointerDown: composeEventHandlers(props.onPointerDown, () => {
      if (context.open) context.onClose();
      isPointerDownRef.current = true;
      document.addEventListener("pointerup", handlePointerUp, { once: true });
    }),
    onFocus: composeEventHandlers(props.onFocus, () => {
      if (!isPointerDownRef.current) context.onOpen();
    }),
    onBlur: composeEventHandlers(props.onBlur, context.onClose),
    onClick: composeEventHandlers(props.onClick, context.onClose),
  });
});

export function Portal({ children, container }) {
  const context = useContext(TooltipContext);
  const [mounted, setMounted] = useState(false);
  useLayoutEffect(() => setMounted(true), []);
  if (!context.open || !mounted) return null;
  return createPortal(children, container || document.body);
}

export const Content = forwardRef(function TooltipContent(props, forwardedRef) {
  const context = useContext(TooltipContext);
  if (!context.open) return null;
  const { side = "top", ...rest } = props;
  return createElement(context.disableHoverableContent ? ContentImpl : ContentHoverable, {
    side,
    ...rest,
    ref: forwardedRef,
  });
});

const ContentHoverable = forwardRef(function TooltipContentHoverable(props, forwardedRef) {
  const context = useContext(TooltipContext);
  const providerContext = useContext(ProviderContext);
  const ref = useRef(null);
  const composedRefs = useComposedRefs(forwardedRef, ref);
  const [pointerGraceArea, setPointerGraceArea] = useState(null);
  const { trigger, onClose } = context;
  const content = ref.current;
  const { onPointerInTransitChange } = providerContext;
  const handleRemoveGraceArea = useCallback(() => {
    setPointerGraceArea(null);
    onPointerInTransitChange(false);
  }, [onPointerInTransitChange]);
  const handleCreateGraceArea = useCallback(
    (event, hoverTarget) => {
      const currentTarget = event.currentTarget;
      const exitPoint = { x: event.clientX, y: event.clientY };
      const exitSide = getExitSideFromRect(exitPoint, currentTarget.getBoundingClientRect());
      const paddedExitPoints = getPaddedExitPoints(exitPoint, exitSide);
      const hoverTargetPoints = getPointsFromRect(hoverTarget.getBoundingClientRect());
      setPointerGraceArea(getHull([...paddedExitPoints, ...hoverTargetPoints]));
      onPointerInTransitChange(true);
    },
    [onPointerInTransitChange],
  );
  useEffect(() => () => handleRemoveGraceArea(), [handleRemoveGraceArea]);
  useEffect(() => {
    if (trigger && content) {
      const handleTriggerLeave = (event) => handleCreateGraceArea(event, content);
      const handleContentLeave = (event) => handleCreateGraceArea(event, trigger);
      trigger.addEventListener("pointerleave", handleTriggerLeave);
      content.addEventListener("pointerleave", handleContentLeave);
      return () => {
        trigger.removeEventListener("pointerleave", handleTriggerLeave);
        content.removeEventListener("pointerleave", handleContentLeave);
      };
    }
  }, [trigger, content, handleCreateGraceArea, handleRemoveGraceArea]);
  useEffect(() => {
    if (pointerGraceArea) {
      const handleTrackPointerGrace = (event) => {
        const target = event.target;
        const pointerPosition = { x: event.clientX, y: event.clientY };
        const hasEnteredTarget = trigger?.contains(target) || content?.contains(target);
        const isPointerOutsideGraceArea = !isPointInPolygon(pointerPosition, pointerGraceArea);
        if (hasEnteredTarget) {
          handleRemoveGraceArea();
        } else if (isPointerOutsideGraceArea) {
          handleRemoveGraceArea();
          onClose();
        }
      };
      document.addEventListener("pointermove", handleTrackPointerGrace);
      return () => document.removeEventListener("pointermove", handleTrackPointerGrace);
    }
  }, [trigger, content, pointerGraceArea, onClose, handleRemoveGraceArea]);
  return createElement(ContentImpl, { ...props, ref: composedRefs });
});

const ContentImpl = forwardRef(function TooltipContentImpl(props, forwardedRef) {
  const {
    children,
    "aria-label": ariaLabel,
    id: idProp,
    side = "top",
    sideOffset = 0,
    align = "center",
    ...contentProps
  } = props;
  const context = useContext(TooltipContext);
  const { onClose } = context;
  const [content, setContent] = useState(null);
  const composedRefs = useComposedRefs(forwardedRef, setContent);

  useEffect(() => {
    document.addEventListener(TOOLTIP_OPEN, onClose);
    return () => document.removeEventListener(TOOLTIP_OPEN, onClose);
  }, [onClose]);
  useEffect(() => {
    if (context.trigger) {
      const handleScroll = (event) => {
        if (event.target instanceof Node && event.target.contains(context.trigger)) onClose();
      };
      window.addEventListener("scroll", handleScroll, { capture: true });
      return () => window.removeEventListener("scroll", handleScroll, { capture: true });
    }
  }, [context.trigger, onClose]);
  const { setContentId } = context;
  useLayoutEffect(() => {
    setContentId(idProp);
    return () => setContentId(undefined);
  }, [idProp, setContentId]);
  // DismissableLayer: Escape and an outside pointerdown dismiss.
  useEffect(() => {
    if (!content) return;
    const onKey = (e) => e.key === "Escape" && onClose();
    const onDown = (e) => !content.contains(e.target) && onClose();
    document.addEventListener("keydown", onKey);
    document.addEventListener("pointerdown", onDown, true);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("pointerdown", onDown, true);
    };
  }, [content, onClose]);

  // PopperContent
  const detectOverflowOptions = { padding: 0, boundary: [], altBoundary: false };
  const { refs, floatingStyles, placement, isPositioned, middlewareData } = useFloating({
    strategy: "fixed",
    placement: side + (align !== "center" ? "-" + align : ""),
    whileElementsMounted: (...args) => autoUpdate(...args, { animationFrame: false }),
    elements: { reference: context.anchor },
    middleware: [
      offset({ mainAxis: sideOffset, alignmentAxis: 0 }),
      shift({ mainAxis: true, crossAxis: false, limiter: limitShift(), ...detectOverflowOptions }),
      flip({ ...detectOverflowOptions }),
      size({
        ...detectOverflowOptions,
        apply: ({ elements, rects, availableWidth, availableHeight }) => {
          const { width: anchorWidth, height: anchorHeight } = rects.reference;
          const contentStyle = elements.floating.style;
          contentStyle.setProperty("--radix-popper-available-width", `${availableWidth}px`);
          contentStyle.setProperty("--radix-popper-available-height", `${availableHeight}px`);
          contentStyle.setProperty("--radix-popper-anchor-width", `${anchorWidth}px`);
          contentStyle.setProperty("--radix-popper-anchor-height", `${anchorHeight}px`);
        },
      }),
      transformOrigin(),
    ],
  });
  const setPlacementState = context.setPlacementState;
  useLayoutEffect(() => {
    setPlacementState(placement);
    return () => setPlacementState(undefined);
  }, [placement, setPlacementState]);
  const [placedSide, placedAlign] = getSideAndAlignFromPlacement(placement);
  const [contentZIndex, setContentZIndex] = useState();
  useLayoutEffect(() => {
    if (content) setContentZIndex(window.getComputedStyle(content).zIndex);
  }, [content]);

  return createElement(
    "div",
    {
      ref: refs.setFloating,
      "data-radix-popper-content-wrapper": "",
      style: {
        ...floatingStyles,
        transform: isPositioned ? floatingStyles.transform : "translate(0, -200%)",
        minWidth: "max-content",
        zIndex: contentZIndex,
        "--radix-popper-transform-origin": [
          middlewareData.transformOrigin?.x,
          middlewareData.transformOrigin?.y,
        ].join(" "),
      },
    },
    createElement(
      "div",
      {
        "data-side": placedSide,
        "data-align": placedAlign,
        "data-state": context.stateAttribute,
        role: ariaLabel ? undefined : "tooltip",
        id: ariaLabel ? undefined : context.contentId,
        ...contentProps,
        ref: composedRefs,
        style: {
          ...contentProps.style,
          "--radix-tooltip-content-transform-origin": "var(--radix-popper-transform-origin)",
          "--radix-tooltip-content-available-width": "var(--radix-popper-available-width)",
          "--radix-tooltip-content-available-height": "var(--radix-popper-available-height)",
          "--radix-tooltip-trigger-width": "var(--radix-popper-anchor-width)",
          "--radix-tooltip-trigger-height": "var(--radix-popper-anchor-height)",
          animation: !isPositioned ? "none" : contentProps.style?.animation,
        },
      },
      children,
      ariaLabel
        ? createElement(
            "span",
            {
              id: context.contentId,
              role: "tooltip",
              style: {
                position: "absolute",
                border: 0,
                width: 1,
                height: 1,
                padding: 0,
                margin: -1,
                overflow: "hidden",
                clip: "rect(0, 0, 0, 0)",
                whiteSpace: "nowrap",
                wordWrap: "normal",
              },
            },
            ariaLabel,
          )
        : null,
    ),
  );
});

const transformOrigin = () => ({
  name: "transformOrigin",
  options: {},
  fn(data) {
    const { placement, rects } = data;
    const [placedSide, placedAlign] = getSideAndAlignFromPlacement(placement);
    const noArrowAlign = { start: "0%", center: "50%", end: "100%" }[placedAlign];
    let x = "";
    let y = "";
    if (placedSide === "bottom") {
      x = noArrowAlign;
      y = "0px";
    } else if (placedSide === "top") {
      x = noArrowAlign;
      y = `${rects.floating.height}px`;
    } else if (placedSide === "right") {
      x = "0px";
      y = noArrowAlign;
    } else if (placedSide === "left") {
      x = `${rects.floating.width}px`;
      y = noArrowAlign;
    }
    return { data: { x, y } };
  },
});

function getSideAndAlignFromPlacement(placement) {
  const [side, align = "center"] = placement.split("-");
  return [side, align];
}

function getExitSideFromRect(point, rect) {
  const top = Math.abs(rect.top - point.y);
  const bottom = Math.abs(rect.bottom - point.y);
  const right = Math.abs(rect.right - point.x);
  const left = Math.abs(rect.left - point.x);
  switch (Math.min(top, bottom, right, left)) {
    case left:
      return "left";
    case right:
      return "right";
    case top:
      return "top";
    case bottom:
      return "bottom";
    default:
      throw new Error("unreachable");
  }
}

function getPaddedExitPoints(exitPoint, exitSide, padding = 5) {
  const { x, y } = exitPoint;
  switch (exitSide) {
    case "top":
      return [
        { x: x - padding, y: y + padding },
        { x: x + padding, y: y + padding },
      ];
    case "bottom":
      return [
        { x: x - padding, y: y - padding },
        { x: x + padding, y: y - padding },
      ];
    case "left":
      return [
        { x: x + padding, y: y - padding },
        { x: x + padding, y: y + padding },
      ];
    case "right":
      return [
        { x: x - padding, y: y - padding },
        { x: x - padding, y: y + padding },
      ];
  }
  return [];
}

function getPointsFromRect({ top, right, bottom, left }) {
  return [
    { x: left, y: top },
    { x: right, y: top },
    { x: right, y: bottom },
    { x: left, y: bottom },
  ];
}

function isPointInPolygon(point, polygon) {
  const { x, y } = point;
  let inside = false;
  for (let i = 0, j = polygon.length - 1; i < polygon.length; j = i++) {
    const xi = polygon[i].x;
    const yi = polygon[i].y;
    const xj = polygon[j].x;
    const yj = polygon[j].y;
    if (yi > y !== yj > y && x < ((xj - xi) * (y - yi)) / (yj - yi) + xi) inside = !inside;
  }
  return inside;
}

// Andrew's monotone chain convex hull.
function getHull(points) {
  const p = points.slice().sort((a, b) => (a.x !== b.x ? a.x - b.x : a.y - b.y));
  if (p.length <= 1) return p;
  const cross = (o, a, b) => (a.x - o.x) * (b.y - o.y) - (a.y - o.y) * (b.x - o.x);
  const upper = [];
  for (const pt of p) {
    while (upper.length >= 2 && cross(upper[upper.length - 2], upper[upper.length - 1], pt) >= 0)
      upper.pop();
    upper.push(pt);
  }
  upper.pop();
  const lower = [];
  for (let i = p.length - 1; i >= 0; i--) {
    const pt = p[i];
    while (lower.length >= 2 && cross(lower[lower.length - 2], lower[lower.length - 1], pt) >= 0)
      lower.pop();
    lower.push(pt);
  }
  lower.pop();
  if (
    upper.length === 1 &&
    lower.length === 1 &&
    upper[0].x === lower[0].x &&
    upper[0].y === lower[0].y
  ) {
    return upper;
  }
  return upper.concat(lower);
}

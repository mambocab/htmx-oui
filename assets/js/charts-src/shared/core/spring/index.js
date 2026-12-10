// A dependency-free spring primitive: a scalar value that eases toward a target,
// retargetable any time, driven by one shared rAF loop. Internal — not part of the
// public API. Used to make hover interactions (crosshair, dots, …) glide instead of
// snap.

export { useIsomorphicLayoutEffect } from "../../../hooks/core/useIsomorphicLayoutEffect.js";
export {
  advanceVector,
  createDataMorph,
  morphAimMode,
  retargetVector,
  vectorAtRest,
} from "./dataMorph.js";

export { FadeFollower } from "./FadeFollower.jsx";
export { springPresets } from "./presets.js";
export { advance, createSpring, isAtRest } from "./spring.js";

export { activeTickCount } from "./ticker.js";
export { useDataMorph } from "./useDataMorph.js";

export { useSeededAim } from "./useSeededAim.js";
export { useSpring } from "./useSpring.js";

export { useTranslate } from "./useTranslate.js";

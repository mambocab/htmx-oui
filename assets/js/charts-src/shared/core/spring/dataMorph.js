// The data morph: N scalars (a series' pixel geometry, flattened) springing
// toward retargetable targets, sharing ONE ticker registration. This is what
// animates a line/area series between data states — the job the CSS
// `transition: d` used to do, minus its failure mode: a restarted CSS tween
// re-samples from progress 0 on every `d` write, so per-frame streaming
// rewrites starved it and the rendered geometry froze. A spring retargets
// from its live position + velocity, so the same churn converges instead.
//
// Layering mirrors spring.ts: `advanceVector` / `vectorAtRest` /
// `retargetVector` / `morphAimMode` are PURE (unit-tested with fixed dt);
// `createDataMorph` is the runtime wrapper wiring them to the shared ticker
// and an `onUpdate` callback (the series component regenerates its `d` string
// there). Component-wise the physics IS spring.ts's `advance`, applied per
// scalar — one tuning table, one behavior.

import { advance, isAtRest } from "./spring.js";
import { registerTick, unregisterTick } from "./ticker.js";

// Scratch state so advanceVector reuses spring.ts's `advance` (the exact same
// integration, substepping and clamping) without per-scalar allocation.
const scratch = { value: 0, velocity: 0, target: 0 };

/**
 * Advance every scalar by `dt` seconds under `config`. Component-wise
 * identical to spring.ts's `advance`. Pure: mutates and returns `state`.
 */
export function advanceVector(state, dt, config) {
  for (let i = 0; i < state.values.length; i++) {
    const value = state.values[i];
    const target = state.targets[i];
    // A missing value (NaN) snaps instead of animating.
    if (!Number.isFinite(value) || !Number.isFinite(target)) {
      state.values[i] = target;
      state.velocities[i] = 0;
      continue;
    }
    scratch.value = value;
    scratch.velocity = state.velocities[i];
    scratch.target = target;
    advance(scratch, dt, config);
    state.values[i] = scratch.value;
    state.velocities[i] = scratch.velocity;
  }
  return state;
}

/** Whether EVERY scalar is within its rest thresholds (the slowest one gates). */
export function vectorAtRest(state, config) {
  for (let i = 0; i < state.values.length; i++) {
    const value = state.values[i];
    const target = state.targets[i];
    // A missing value is at rest once snapped (Object.is(NaN, NaN) is true).
    if (!Number.isFinite(value) || !Number.isFinite(target)) {
      if (!Object.is(value, target)) return false;
      continue;
    }
    scratch.value = value;
    scratch.velocity = state.velocities[i];
    scratch.target = target;
    if (!isAtRest(scratch, config)) return false;
  }
  return true;
}

/**
 * Point the state at `targets`. Same length → glide (values + velocities
 * survive, only targets move — the retarget-from-flight property). Different
 * length (or no state yet) → rebuild snapped AT the targets, since old and
 * new geometry have no point correspondence. Pure.
 */
export function retargetVector(state, targets) {
  if (state === null || state.values.length !== targets.length) {
    return {
      state: {
        values: Float64Array.from(targets),
        velocities: new Float64Array(targets.length),
        targets: Float64Array.from(targets),
      },
      resized: true,
    };
  }
  state.targets.set(targets);
  return { state, resized: false };
}

/**
 * The snap-vs-glide decision, in one testable place:
 * snap when the caller says so (`isAnimationActive` off — the default and
 * every c1 surface — or printing, folded upstream by useEffectiveAnimation),
 * when the user prefers reduced motion, or when the point count changed.
 */
export function morphAimMode(snapRequested, reducedMotion, resized) {
  return snapRequested || reducedMotion || resized ? "snap" : "glide";
}

// Cached MediaQueryList: aim() runs per data tick (every frame under
// streaming), so unlike spring.ts's per-create probe this one must not
// allocate per call. `undefined` = not probed yet, `null` = unavailable.
let reducedMotionQuery;
function prefersReducedMotion() {
  if (reducedMotionQuery === undefined) {
    reducedMotionQuery =
      typeof window !== "undefined" && typeof window.matchMedia === "function"
        ? window.matchMedia("(prefers-reduced-motion: reduce)")
        : null;
  }
  return reducedMotionQuery?.matches ?? false;
}

export function createDataMorph(config, onUpdate) {
  let state = null;
  let cfg = config;
  let running = false;

  const tick = (dt) => {
    if (state === null) {
      running = false;
      return false;
    }
    advanceVector(state, dt, cfg);
    if (vectorAtRest(state, cfg)) {
      state.values.set(state.targets);
      state.velocities.fill(0);
      onUpdate(state.values);
      running = false;
      return false; // settled → deregister
    }
    onUpdate(state.values);
    return true;
  };

  return {
    aim(targets, snap = false) {
      const next = retargetVector(state, targets);
      state = next.state;
      if (morphAimMode(snap, prefersReducedMotion(), next.resized) === "snap") {
        state.values.set(state.targets);
        state.velocities.fill(0);
        if (running) {
          running = false;
          unregisterTick(tick);
        }
        onUpdate(state.values);
        return;
      }
      // Write the CURRENT animated values synchronously: aim() runs in a
      // layout effect right after React committed the new target `d`, so this
      // pre-paint write is what keeps a mid-glide retarget from flashing the
      // target for one frame.
      onUpdate(state.values);
      if (!vectorAtRest(state, cfg) && !running) {
        running = true;
        registerTick(tick);
      }
    },
    setConfig(next) {
      cfg = next;
    },
    stop() {
      running = false;
      unregisterTick(tick);
    },
  };
}

// A minimal React-compatible renderer for the chart islands.
//
// The chart sources under charts-src are upstream's React components with the
// TypeScript removed; they import "react" through lib/react.js, which is this
// module. Keeping upstream's component code verbatim (same hooks, same render
// order, same props) is what makes the DOM and the interaction behaviour match
// upstream; the page still ships no framework, only this file.
//
// Implemented React 19 semantics, limited to what the charts use. Each point is
// checked against real React by reference/scripts/charts-diff.mjs:
//   - function components, memo, forwardRef (React 19: `ref` is a plain prop
//     of components), Fragment, context providers, portals;
//   - hooks: useState, useMemo, useCallback, useRef, useEffect,
//     useLayoutEffect, useInsertionEffect, useContext, useId,
//     useSyncExternalStore;
//   - keyed child reconciliation, one DOM text node per text child; bail-outs
//     for memo, for an unchanged element, and for a state update that leaves
//     the state unchanged (with React's one extra render after an update);
//   - React DOM's prop rules: className/htmlFor, camelCase SVG presentation
//     attributes, style objects ("px" for unitless-less numbers), boolean and
//     aria/data attribute stringification;
//   - React's event system: listeners delegated to the root and portal
//     containers, synthetic events that bubble through the component tree
//     (out of portals), capture-phase props (onClickCapture), stopPropagation,
//     onMouseEnter/Leave and onPointerEnter/Leave computed from over/out
//     events like React's EnterLeaveEventPlugin, non-bubbling onScroll;
//   - scheduling: updates from discrete events, layout effects, flushSync and
//     external-store changes render in a microtask (SyncLane); others in a
//     later task; all pending updates render together (React 19's unified
//     sync lane group);
//   - commit phases: mutation (deletions parent-first, layout-effect and ref
//     cleanups), layout (refs and layout effects, children first), passive
//     (all cleanups, then all effects); passive effects run at the end of a
//     sync commit, otherwise in a later task, and always before the next
//     render; callback refs may return a cleanup (React 19).
//
// Known differences (see docs/adr/0004): DOM nodes are created and patched
// while rendering rather than in a separate mutation phase (only visible to a
// component that reads the DOM during render), no error boundaries, Suspense
// or transitions, and onMouseEnter treats the page around an island as if it
// were part of the same React tree (as it is upstream).

export const Fragment = Symbol.for("react.fragment");
const PORTAL = Symbol("Portal");
const ROOT = Symbol("Root");
const SVG_NS = "http://www.w3.org/2000/svg";
const XLINK_NS = "http://www.w3.org/1999/xlink";

/** react/jsx-runtime `jsx`: props already carry children; key is separate. */
export function jsx(type, props, key) {
  let ref = null;
  let p = props;
  if (typeof type === "string" && props && "ref" in props) {
    p = { ...props };
    ref = p.ref;
    delete p.ref;
  }
  if (p && "key" in p) {
    p = p === props ? { ...props } : p;
    if (key === undefined) key = p.key;
    delete p.key;
  }
  return { type, props: p || {}, key: key == null ? null : String(key), ref };
}

/** React.createElement */
export function createElement(type, props, ...children) {
  const p = { ...(props || {}) };
  if (children.length === 1) p.children = children[0];
  else if (children.length > 1) p.children = children;
  return jsx(type, p);
}

/** ReactDOM.createPortal */
export function createPortal(children, container) {
  return { type: PORTAL, props: { children }, key: null, ref: null, container };
}

/** React.memo */
export function memo(fn, compare) {
  const m = (props) => fn(props);
  m._memo = compare || shallowEqual;
  m._inner = fn;
  return m;
}

/** React.forwardRef: the render function gets `ref` as its second argument. */
export function forwardRef(render) {
  return (props) => {
    if (!("ref" in props)) return render(props, null);
    const { ref, ...rest } = props;
    return render(rest, ref ?? null);
  };
}

/** React.createContext */
export function createContext(defaultValue) {
  const ctx = { _default: defaultValue };
  ctx.Provider = { _provider: true, ctx };
  return ctx;
}

// Instance tree.
//
// An instance is React's fiber, without double buffering. Render-time state:
//   alive      false once a reconcile dropped it (setState is then a no-op)
//   mounted    false once its deletion was committed
//   lanes      it has an update to render
//   fx / sub   it / something below it has work for the commit phases
//   deletions  children dropped by the last reconcile, deleted at commit

let current = null; // component instance being rendered
let hookIndex = 0;
let idCounter = 0;

function normalizeChildren(children, out = [], prefix = "") {
  if (children == null || typeof children === "boolean") return out;
  if (Array.isArray(children)) {
    children.forEach((c, i) => {
      if (Array.isArray(c)) normalizeChildren(c, out, prefix + i + ":");
      else pushChild(c, out, prefix, i);
    });
    return out;
  }
  pushChild(children, out, prefix, 0);
  return out;
}

function pushChild(c, out, prefix, i) {
  if (c == null || typeof c === "boolean" || c === "") return; // React creates no node for ""
  if (typeof c !== "object") {
    out.push({ type: "#text", props: { text: String(c) }, key: null, _k: prefix + "#" + i });
    return;
  }
  out.push({ ...c, _el: c, _k: c.key != null ? prefix + "k:" + c.key : prefix + "#" + i });
}

const childNs = (inst) => (inst.type === "foreignObject" ? null : inst.ns);

// Commit work is found by walking down from the roots along `sub` flags.
const commitRoots = new Set();
function flag(inst) {
  inst.fx = true;
  for (let p = inst; p; p = p.parent) {
    if (!p.parent) {
      commitRoots.add(p);
      break;
    }
    if (p.parent.sub) break;
    p.parent.sub = true;
  }
}

function mount(vnode, parent, ns) {
  const inst = {
    type: vnode.type,
    vnode,
    props: vnode.props,
    parent,
    depth: parent ? parent.depth + 1 : 0,
    children: [],
    dom: null,
    ns,
    hooks: null,
    alive: true,
    mounted: true,
    lanes: false,
  };
  const t = vnode.type;
  if (t === "#text") {
    inst.dom = document.createTextNode(vnode.props.text);
    inst.dom.__inst = inst;
  } else if (typeof t === "string") {
    if (t === "svg") inst.ns = SVG_NS;
    const root = adoptTarget(inst);
    if (root) {
      inst.dom = root;
      for (const a of Array.from(root.attributes)) {
        if (!a.name.startsWith("data-oui")) root.removeAttribute(a.name);
      }
      while (root.firstChild) root.removeChild(root.firstChild);
    } else {
      inst.dom = inst.ns ? document.createElementNS(inst.ns, t) : document.createElement(t);
    }
    inst.dom.__inst = inst;
    setProps(inst, {}, vnode.props);
    inst.children = reconcile(inst, [], normalizeChildren(vnode.props.children), childNs(inst));
    place(inst.dom, inst.children);
    if (vnode.ref) {
      inst.nextRef = vnode.ref;
      inst.refChanged = true;
      flag(inst);
    }
  } else if (t === PORTAL) {
    inst.container = vnode.container;
    listenTo(inst.container);
    inst.children = reconcile(inst, [], normalizeChildren(vnode.props.children), null);
    placePortal(inst);
  } else if (t === Fragment) {
    inst.children = reconcile(inst, [], normalizeChildren(vnode.props.children), ns);
  } else if (t && t._provider) {
    inst.ctx = t.ctx;
    inst.value = vnode.props.value;
    inst.consumers = new Set();
    inst.children = reconcile(inst, [], normalizeChildren(vnode.props.children), ns);
  } else if (typeof t === "function") {
    inst.hooks = [];
    renderComponent(inst, true);
  } else {
    throw new Error("charts runtime: unsupported element type " + String(t));
  }
  return inst;
}

// The island's root element is adopted, not created: the first host element
// mounted with no host ancestor takes over the server-emitted placeholder.
let adoptEl = null;
function adoptTarget(inst) {
  if (!adoptEl) return null;
  for (let p = inst.parent; p; p = p.parent) {
    if (typeof p.type === "string" || p.type === PORTAL) return null;
    if (p.type === ROOT) {
      const el = adoptEl;
      adoptEl = null;
      return el;
    }
  }
  return null;
}

// Render a function component. `propsChanged` is React's didReceiveUpdate
// from props (a new props object); without it, and with no state, store or
// context change, the render bails out: no effects, children kept.
function renderComponent(inst, propsChanged) {
  const hadUpdate = inst.lanes;
  inst.lanes = false;
  dirty.delete(inst);
  inst.didUpdate = false;
  const prev = current;
  const prevIdx = hookIndex;
  current = inst;
  let out;
  try {
    const fn = inst.type._memo ? inst.type._inner : inst.type;
    for (let pass = 0; ; pass++) {
      hookIndex = 0;
      inst.renderPhaseUpdate = false;
      inst.nextFx = [];
      out = fn(inst.props);
      if (!inst.renderPhaseUpdate || pass > 25) break;
    }
  } finally {
    current = prev;
    hookIndex = prevIdx;
  }
  const bail = !propsChanged && !inst.didUpdate && !inst.ctxChanged;
  inst.ctxChanged = false;
  // React keeps an update's lanes on the alternate fiber until the next
  // render that bails out, so one more same-value setState renders once.
  inst.stale = hadUpdate ? !bail : false;
  const fx = inst.nextFx;
  inst.nextFx = null;
  if (bail) return;
  if (fx.length) {
    for (const [hk, fn, deps] of fx) {
      hk.fn = fn;
      hk.deps = deps;
      hk.has = true;
      hk.ran = true;
    }
    flag(inst);
  }
  inst.children = reconcile(inst, inst.children, normalizeChildren(out), inst.ns);
}

function update(inst, vnode) {
  const t = inst.type;
  const old = inst.props;
  // The same element object as last time: React bails out of the subtree
  // (descendants with their own updates still render, from the dirty set).
  if (vnode._el && inst.vnode._el === vnode._el && !inst.lanes) {
    inst.vnode = vnode;
    return;
  }
  inst.vnode = vnode;
  inst.props = vnode.props;
  if (t === "#text") {
    if (old.text !== vnode.props.text) inst.dom.data = vnode.props.text;
  } else if (typeof t === "string") {
    setProps(inst, old, vnode.props);
    inst.children = reconcile(
      inst,
      inst.children,
      normalizeChildren(vnode.props.children),
      childNs(inst),
    );
    place(inst.dom, inst.children);
    const ref = vnode.ref ?? null;
    if ((inst.refChanged ? inst.nextRef : inst.ref) !== ref) {
      inst.nextRef = ref;
      inst.refChanged = true;
      flag(inst);
    }
  } else if (t === PORTAL) {
    inst.children = reconcile(inst, inst.children, normalizeChildren(vnode.props.children), null);
    placePortal(inst);
  } else if (t === Fragment) {
    inst.children = reconcile(
      inst,
      inst.children,
      normalizeChildren(vnode.props.children),
      inst.ns,
    );
  } else if (t && t._provider) {
    if (!Object.is(inst.value, vnode.props.value)) {
      inst.value = vnode.props.value;
      for (const c of inst.consumers) {
        if (!c.alive) continue;
        c.ctxChanged = true;
        c.lanes = true;
        dirty.add(c);
      }
    }
    inst.children = reconcile(
      inst,
      inst.children,
      normalizeChildren(vnode.props.children),
      inst.ns,
    );
  } else {
    if (t._memo && t._memo(old, vnode.props)) {
      inst.props = old; // React keeps the previous props object
      if (!inst.lanes && !inst.ctxChanged) return;
      renderComponent(inst, false);
      return;
    }
    renderComponent(inst, old !== vnode.props);
  }
}

function shallowEqual(a, b) {
  if (Object.is(a, b)) return true;
  if (!a || !b || typeof a !== "object" || typeof b !== "object") return false;
  const ka = Object.keys(a);
  if (ka.length !== Object.keys(b).length) return false;
  return ka.every((k) => Object.prototype.hasOwnProperty.call(b, k) && Object.is(a[k], b[k]));
}

function reconcile(parent, oldChildren, vnodes, ns) {
  const byKey = new Map();
  oldChildren.forEach((c, i) => {
    c.index = i;
    byKey.set(c.vnode._k, c);
  });
  const next = [];
  let lastPlaced = 0;
  for (const v of vnodes) {
    const o = byKey.get(v._k);
    if (o && o.type === v.type && (v.type !== PORTAL || o.container === v.container)) {
      byKey.delete(v._k);
      update(o, v);
      if (o.index < lastPlaced) o.placed = true;
      else lastPlaced = o.index;
      next.push(o);
    } else {
      const m = mount(v, parent, ns);
      m.placed = true;
      next.push(m);
    }
  }
  if (byKey.size) {
    for (const o of byKey.values()) {
      markDead(o);
      (parent.deletions || (parent.deletions = [])).push(o);
    }
    flag(parent);
  }
  return next;
}

function markDead(inst) {
  inst.alive = false;
  dirty.delete(inst);
  for (const c of inst.children) markDead(c);
}

function domNodes(inst, out = []) {
  if (inst.type === PORTAL) return out;
  if (inst.type === "#text" || typeof inst.type === "string") {
    out.push(inst.dom);
    return out;
  }
  for (const c of inst.children) domNodes(c, out);
  return out;
}

// React's placement: a kept child whose old index is below the last kept
// child's old index is moved (and new children inserted) before the next
// sibling that stays put; everything else is left where it is. Which nodes
// move matters: moving the node under the pointer changes the over/out events.
function collectPlacement(inst, out, moving) {
  moving = moving || inst.placed;
  inst.placed = false;
  if (inst.type === PORTAL) return;
  if (inst.type === "#text" || typeof inst.type === "string") {
    out.push([inst.dom, moving]);
    return;
  }
  for (const c of inst.children) collectPlacement(c, out, moving);
}

function place(parentDom, children) {
  const want = [];
  for (const c of children) collectPlacement(c, want, false);
  // Each moved node goes before the next node that stays, in tree order.
  const before = new Array(want.length);
  let next = null;
  for (let i = want.length - 1; i >= 0; i--) {
    before[i] = next;
    const [n, moving] = want[i];
    if (!moving && n.parentNode === parentDom) next = n;
  }
  want.forEach(([n, moving], i) => {
    if (moving || n.parentNode !== parentDom) parentDom.insertBefore(n, before[i]);
  });
}

function placePortal(inst) {
  place(inst.container, inst.children);
}

// Re-place a re-rendered component's DOM within its nearest host ancestor.
function replace(inst) {
  for (let p = inst.parent; p; p = p.parent) {
    if (typeof p.type === "string") return place(p.dom, p.children);
    if (p.type === PORTAL) return placePortal(p);
    if (p.type === ROOT) return;
  }
}

// Commit.

let phase = null; // "mutation" | "layout" while committing
let pendingPassive = null; // [unmounts, mounts] of the last commit
let inPassive = false;

function runCleanup(hk) {
  const c = hk.cleanup;
  if (c) {
    hk.cleanup = null;
    c();
  }
}
function runCreate(hk) {
  const r = hk.fn();
  hk.cleanup = typeof r === "function" ? r : null;
}
function effectsOf(inst, kind) {
  const out = [];
  if (inst.hooks) for (const hk of inst.hooks) if (hk && hk.kind === kind) out.push(hk);
  return out;
}

function setRef(ref, value) {
  if (typeof ref === "function") return ref(value);
  if (ref) ref.current = value;
}
function detachRef(inst) {
  const ref = inst.ref;
  if (!ref) return;
  const cleanup = inst.refCleanup;
  inst.ref = null;
  inst.refCleanup = null;
  if (typeof cleanup === "function") cleanup();
  else setRef(ref, null);
}

// Deleted subtree, mutation phase: parent first; layout cleanups and ref
// detaches run while the nodes are still in the document.
function deleteMutation(inst, removeHost) {
  inst.mounted = false;
  const t = inst.type;
  if (t === "#text") {
    if (removeHost) inst.dom.remove();
    return;
  }
  if (typeof t === "string") {
    detachRef(inst);
    for (const c of inst.children) deleteMutation(c, false);
    if (removeHost && !inst.dom.__ouiAdopted) inst.dom.remove();
    return;
  }
  if (inst.hooks) {
    for (const hk of effectsOf(inst, "insertion")) runCleanup(hk);
    for (const hk of effectsOf(inst, "layout")) runCleanup(hk);
  }
  if (inst.subs) for (const p of inst.subs) p.consumers.delete(inst);
  for (const c of inst.children) deleteMutation(c, t === PORTAL || removeHost);
}

// Deleted subtree, passive phase: parent first.
function deletePassive(inst) {
  if (inst.hooks) for (const hk of effectsOf(inst, "passive")) runCleanup(hk);
  for (const c of inst.children) deletePassive(c);
}

function mutationWalk(inst, unmounts, mounts) {
  if (inst.deletions) {
    const ds = inst.deletions;
    inst.deletions = null;
    for (const d of ds) {
      deleteMutation(d, true);
      unmounts.push(() => deletePassive(d));
    }
  }
  for (const c of inst.children) if (c.fx || c.sub) mutationWalk(c, unmounts, mounts);
  if (!inst.fx) return;
  if (inst.hooks) {
    for (const hk of effectsOf(inst, "insertion")) {
      if (!hk.has) continue;
      runCleanup(hk);
      runCreate(hk);
      hk.has = false;
    }
    for (const hk of effectsOf(inst, "layout")) if (hk.has) runCleanup(hk);
    for (const hk of effectsOf(inst, "passive")) {
      if (!hk.has) continue;
      hk.has = false;
      const fn = hk.fn;
      unmounts.push(() => runCleanup(hk));
      mounts.push(() => {
        const r = fn();
        hk.cleanup = typeof r === "function" ? r : null;
      });
    }
  } else if (inst.refChanged) {
    detachRef(inst);
  }
}

function layoutWalk(inst) {
  for (const c of inst.children) if (c.fx || c.sub) layoutWalk(c);
  inst.sub = false;
  if (!inst.fx) return;
  inst.fx = false;
  if (inst.hooks) {
    for (const hk of effectsOf(inst, "layout")) {
      if (!hk.has) continue;
      hk.has = false;
      runCreate(hk);
    }
  } else if (inst.refChanged) {
    inst.refChanged = false;
    const ref = inst.nextRef;
    inst.nextRef = null;
    inst.ref = ref || null;
    if (ref) inst.refCleanup = setRef(ref, inst.dom);
  }
}

function commit(sync) {
  const roots = [...commitRoots];
  commitRoots.clear();
  const unmounts = [];
  const mounts = [];
  phase = "mutation";
  try {
    for (const r of roots) mutationWalk(r, unmounts, mounts);
    phase = "layout";
    for (const r of roots) layoutWalk(r);
  } finally {
    phase = null;
  }
  if (unmounts.length || mounts.length) {
    pendingPassive = [unmounts, mounts];
    if (sync) flushPassive();
    else scheduleTask(flushPassive);
  }
}

function flushPassive() {
  if (!pendingPassive) return;
  const [unmounts, mounts] = pendingPassive;
  pendingPassive = null;
  inPassive = true;
  try {
    for (const f of unmounts) f();
    for (const f of mounts) f();
  } finally {
    inPassive = false;
  }
}

// Scheduling.
//
// React 19 renders SyncLane, InputContinuousLane and DefaultLane updates as
// one batch. Sync updates (discrete events, commit phase, flushSync, external
// stores) are flushed in a microtask; otherwise the batch renders in a task.

const dirty = new Set();
let syncPending = false;
let microtaskQueued = false;
let taskQueued = false;
let rendering = false;
let flushSyncDepth = 0;

const DISCRETE = new Set(
  (
    "beforetoggle cancel click close contextmenu copy cut auxclick dblclick dragend dragstart drop " +
    "focusin focusout input invalid keydown keypress keyup mousedown mouseup paste pause play " +
    "pointercancel pointerdown pointerup ratechange reset seeked submit toggle touchcancel touchend " +
    "touchstart volumechange change selectionchange textInput compositionstart compositionend " +
    "compositionupdate beforeblur afterblur beforeinput blur fullscreenchange fullscreenerror focus " +
    "hashchange popstate select selectstart"
  ).split(" "),
);

function isSyncUpdate() {
  if (flushSyncDepth || phase) return true;
  if (inPassive) return false;
  if (dispatchPriority !== null) return dispatchPriority;
  const e = typeof window !== "undefined" ? window.event : undefined;
  return !!e && DISCRETE.has(e.type);
}

function scheduleUpdate(inst, sync) {
  inst.lanes = true;
  dirty.add(inst);
  if (sync) syncPending = true;
  ensureScheduled();
}

function ensureScheduled() {
  if (syncPending) {
    if (!microtaskQueued) {
      microtaskQueued = true;
      queueMicrotask(() => {
        microtaskQueued = false;
        if (syncPending) performWork(true);
      });
    }
  } else if (dirty.size && !taskQueued) {
    taskQueued = true;
    scheduleTask(() => {
      taskQueued = false;
      performWork(false);
    });
  }
}

// Updates from timers, observers and continuous events render in a later
// task, scheduled through a MessageChannel as React's scheduler does.
let channel = null;
const tasks = [];
function scheduleTask(fn) {
  if (!channel && typeof MessageChannel === "function") {
    channel = new MessageChannel();
    channel.port1.onmessage = () => tasks.shift()?.();
  }
  if (!channel) return setTimeout(fn, 0);
  tasks.push(fn);
  channel.port2.postMessage(null);
}

function performWork(syncOnly) {
  if (rendering || phase) return;
  for (let guard = 0; guard < 100; guard++) {
    flushPassive();
    if (!dirty.size || (syncOnly && !syncPending)) break;
    const sync = syncPending;
    syncPending = false;
    rendering = true;
    try {
      for (;;) {
        let next = null;
        for (const d of dirty) if (d.alive && d.lanes && (!next || d.depth < next.depth)) next = d;
        if (!next) break;
        if (next.type === ROOT) renderRoot(next);
        else {
          renderComponent(next, false);
          replace(next);
        }
      }
      dirty.clear();
    } finally {
      rendering = false;
    }
    commit(sync);
    // Updates from layout effects are sync and render before returning;
    // others wait for their task.
    if (!syncPending) break;
    syncOnly = true;
  }
  ensureScheduled();
}

/** ReactDOM.flushSync */
export function flushSync(fn) {
  if (phase || rendering) return fn ? fn() : undefined;
  let r;
  flushSyncDepth++;
  try {
    r = fn ? fn() : undefined;
  } finally {
    flushSyncDepth--;
  }
  if (!flushSyncDepth) {
    flushPassive();
    if (syncPending) performWork(true);
  }
  return r;
}

// Hooks.

function hookSlot() {
  if (!current) throw new Error("charts runtime: hook called outside a component");
  return [current, current.hooks, hookIndex++];
}

const depsChanged = (a, b) =>
  !a || !b || a.length !== b.length || a.some((x, i) => !Object.is(x, b[i]));

export function useState(init) {
  const [inst, hooks, i] = hookSlot();
  let hk = hooks[i];
  if (!hk) {
    hk = hooks[i] = { s: typeof init === "function" ? init() : init, queue: [] };
    hk.set = (action) => {
      if (!inst.alive) return;
      const u = { action, eager: false, value: undefined };
      if (inst === current) {
        hk.queue.push(u);
        inst.renderPhaseUpdate = true;
        return;
      }
      // React's eager bail-out: computed now, dropped when equal (the update
      // stays queued but nothing is scheduled).
      if (!inst.lanes && !inst.stale) {
        u.eager = true;
        u.value = typeof action === "function" ? action(hk.s) : action;
        if (Object.is(u.value, hk.s)) {
          hk.queue.push(u);
          return;
        }
      }
      hk.queue.push(u);
      scheduleUpdate(inst, isSyncUpdate());
    };
  } else if (hk.queue.length) {
    let s = hk.s;
    const q = hk.queue;
    hk.queue = [];
    for (const u of q) s = u.eager ? u.value : typeof u.action === "function" ? u.action(s) : u.action;
    if (!Object.is(s, hk.s)) {
      hk.s = s;
      inst.didUpdate = true;
    }
  }
  return [hk.s, hk.set];
}

export function useMemo(fn, deps) {
  const [, hooks, i] = hookSlot();
  const hk = hooks[i];
  if (!hk || depsChanged(hk.deps, deps)) hooks[i] = { v: fn(), deps };
  return hooks[i].v;
}

export const useCallback = (fn, deps) => useMemo(() => fn, deps);

export function useRef(init) {
  const [, hooks, i] = hookSlot();
  if (!hooks[i]) hooks[i] = { current: init };
  return hooks[i];
}

function effectHook(kind, fn, deps, force) {
  const [inst, hooks, i] = hookSlot();
  let hk = hooks[i];
  if (!hk) hk = hooks[i] = { kind, deps: undefined, cleanup: null, fn, ran: false, has: false };
  const run = !hk.ran || force || depsChanged(hk.deps, deps);
  if (run) inst.nextFx.push([hk, fn, deps]);
  return run;
}

export const useEffect = (fn, deps) => void effectHook("passive", fn, deps);
export const useLayoutEffect = (fn, deps) => void effectHook("layout", fn, deps);
export const useInsertionEffect = (fn, deps) => void effectHook("insertion", fn, deps);

export function useContext(ctx) {
  const inst = current;
  let value = ctx._default;
  let found = false;
  // Subscribed to every provider of the context above, as React re-renders a
  // consumer when an outer provider changes even under a nested one.
  for (let p = inst.parent; p; p = p.parent) {
    if (p.ctx === ctx) {
      p.consumers.add(inst);
      (inst.subs || (inst.subs = new Set())).add(p);
      if (!found) {
        value = p.value;
        found = true;
      }
    }
  }
  return value;
}

/** React 19 client ids look like `_r_0_`. */
export function useId() {
  const [, hooks, i] = hookSlot();
  if (!hooks[i]) hooks[i] = { id: "_r_" + (idCounter++).toString(32) + "_" };
  return hooks[i].id;
}

/**
 * React's useSyncExternalStore: the snapshot is read while rendering; the
 * store is subscribed in a passive effect, re-checked after commit, and a
 * change re-renders the component synchronously (SyncLane).
 */
export function useSyncExternalStore(subscribe, getSnapshot) {
  const [inst, hooks, i] = hookSlot();
  const value = getSnapshot();
  let st = hooks[i];
  if (!st) st = hooks[i] = { rendered: value, store: { value, getSnapshot } };
  else if (!Object.is(st.rendered, value)) {
    st.rendered = value;
    inst.didUpdate = true;
  }
  const store = st.store;
  const changed = () => {
    try {
      return !Object.is(store.value, store.getSnapshot());
    } catch {
      return true;
    }
  };
  const force = () => {
    if (inst.alive) scheduleUpdate(inst, true);
  };
  const resubscribe = effectHook(
    "passive",
    () => subscribe(() => changed() && force()),
    [subscribe],
  );
  const first = !hooks[hookIndex];
  effectHook(
    "passive",
    () => {
      store.value = value;
      store.getSnapshot = getSnapshot;
      if (changed()) force();
    },
    [],
    first || store.getSnapshot !== getSnapshot || !Object.is(store.value, value) || resubscribe,
  );
  return value;
}

// Props (React DOM rules)

// React's isUnitlessNumber (CSSProperty.js), kebab-cased.
const UNITLESS = new Set(
  (
    "animation-iteration-count aspect-ratio border-image-outset border-image-slice border-image-width " +
    "box-flex box-flex-group box-ordinal-group column-count columns flex flex-grow flex-positive " +
    "flex-shrink flex-negative flex-order grid-area grid-row grid-row-end grid-row-span grid-row-start " +
    "grid-column grid-column-end grid-column-span grid-column-start font-weight line-clamp line-height " +
    "opacity order orphans scale tab-size widows z-index zoom fill-opacity flood-opacity stop-opacity " +
    "stroke-dasharray stroke-dashoffset stroke-miterlimit stroke-opacity stroke-width"
  ).split(" "),
);
const kebab = (s) => (s.startsWith("--") ? s : s.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase()));

function styleValue(name, v) {
  if (v == null || typeof v === "boolean" || v === "") return "";
  if (typeof v === "number" && v !== 0 && !name.startsWith("--") && !UNITLESS.has(name))
    return v + "px";
  return String(v).trim();
}

function setStyle(dom, oldS, newS) {
  oldS = oldS || {};
  newS = newS || {};
  for (const k in oldS) {
    if (!(k in newS)) dom.style.setProperty(kebab(k), "");
  }
  for (const k in newS) {
    if (!(k in oldS) || oldS[k] !== newS[k]) {
      const name = kebab(k);
      dom.style.setProperty(name, styleValue(name, newS[k]));
    }
  }
}

// React DOM's camelCase → attribute-name table (the SVG presentation
// attributes the charts and icons use; others pass through unchanged).
const ATTR = { className: "class", htmlFor: "for", tabIndex: "tabindex", xlinkHref: "xlink:href" };
for (const n of (
  "alignmentBaseline baselineShift clipPath clipRule colorInterpolation colorInterpolationFilters " +
  "dominantBaseline fillOpacity fillRule floodColor floodOpacity fontFamily fontSize fontStyle " +
  "fontWeight letterSpacing lightingColor markerEnd markerMid markerStart paintOrder pointerEvents " +
  "shapeRendering stopColor stopOpacity strokeDasharray strokeDashoffset strokeLinecap strokeLinejoin " +
  "strokeMiterlimit strokeOpacity strokeWidth textAnchor textDecoration textRendering transformOrigin " +
  "vectorEffect wordSpacing writingMode"
).split(" "))
  ATTR[n] = kebab(n);
const BOOLEAN = new Set([
  "disabled",
  "hidden",
  "checked",
  "selected",
  "readOnly",
  "required",
  "open",
  "multiple",
  "autoFocus",
]);
const BOOLEANISH = new Set([
  "draggable",
  "spellCheck",
  "contentEditable",
  "focusable",
  "autoReverse",
  "externalResourcesRequired",
  "preserveAlpha",
]);

function setProps(inst, old, next) {
  const dom = inst.dom;
  for (const k in old) {
    if (k === "children" || k in next) continue;
    applyProp(inst, dom, k, old[k], undefined);
  }
  for (const k in next) {
    if (k === "children") continue;
    if (old[k] !== next[k] || (k === "style" && !(k in old)))
      applyProp(inst, dom, k, old[k], next[k]);
  }
}

function applyProp(inst, dom, k, ov, nv) {
  if (k === "style") return setStyle(dom, ov, nv);
  if (k === "dangerouslySetInnerHTML") {
    dom.innerHTML = nv?.__html ?? "";
    return;
  }
  if (k.length > 2 && (k[0] === "o" || k[0] === "O") && (k[1] === "n" || k[1] === "N")) {
    // Event props are read from the instance at dispatch time; React adds a
    // listener on the element itself only for non-bubbling events.
    const type = NON_DELEGATED_PROP[k];
    if (type && nv != null) listenNonDelegated(dom, type);
    return;
  }
  if (k === "suppressHydrationWarning" || k === "suppressContentEditableWarning") return;
  const name = ATTR[k] || k;
  let value = nv;
  if (name.startsWith("data-") || name.startsWith("aria-") || BOOLEANISH.has(k)) {
    if (typeof value === "boolean") value = String(value);
  } else if (BOOLEAN.has(k)) {
    value = value ? "" : null;
  } else if (
    typeof value === "boolean" ||
    typeof value === "function" ||
    typeof value === "symbol"
  ) {
    value = null;
  }
  if (value == null) {
    if (name === "xlink:href") dom.removeAttributeNS(XLINK_NS, "href");
    else dom.removeAttribute(name);
  } else if (name === "xlink:href") dom.setAttributeNS(XLINK_NS, name, String(value));
  else dom.setAttribute(name, String(value));
}

// Events (React DOM's event system)

// DOM event type → React prop name (React's simpleEventPluginEvents and the
// renamed ones). Enter/leave props are handled separately.
const PROP = {
  dblclick: "onDoubleClick",
  focusin: "onFocus",
  focusout: "onBlur",
  animationend: "onAnimationEnd",
  animationiteration: "onAnimationIteration",
  animationstart: "onAnimationStart",
  transitionrun: "onTransitionRun",
  transitionstart: "onTransitionStart",
  transitioncancel: "onTransitionCancel",
  transitionend: "onTransitionEnd",
  beforeinput: "onBeforeInput",
  change: "onChange",
};
for (const n of (
  "abort auxClick beforeToggle cancel canPlay canPlayThrough click close contextMenu copy cut drag " +
  "dragEnd dragEnter dragExit dragLeave dragOver dragStart drop durationChange emptied encrypted ended " +
  "error gotPointerCapture input invalid keyDown keyPress keyUp load loadedData loadedMetadata " +
  "loadStart lostPointerCapture mouseDown mouseMove mouseOut mouseOver mouseUp paste pause play " +
  "playing pointerCancel pointerDown pointerMove pointerOut pointerOver pointerUp progress rateChange " +
  "reset resize seeked seeking stalled submit suspend timeUpdate touchCancel touchEnd touchStart " +
  "volumeChange scroll scrollEnd toggle touchMove waiting wheel"
).split(" "))
  PROP[n.toLowerCase()] = "on" + n[0].toUpperCase() + n.slice(1);
// React's nonDelegatedEvents: listened to on the element (bubble) and on the
// root (capture) only.
const NON_DELEGATED = new Set(
  (
    "abort canplay canplaythrough durationchange emptied encrypted ended error loadeddata " +
    "loadedmetadata loadstart pause play playing progress ratechange resize seeked seeking stalled " +
    "suspend timeupdate volumechange waiting beforetoggle cancel close invalid load scroll scrollend toggle"
  ).split(" "),
);
const NON_DELEGATED_PROP = {};
for (const t of NON_DELEGATED) NON_DELEGATED_PROP[PROP[t]] = t;
const PASSIVE_EVENTS = new Set(["touchstart", "touchmove", "wheel"]);
const MOUSE_PROPS = new Set(
  "onClick onDoubleClick onMouseDown onMouseMove onMouseUp onMouseEnter".split(" ").flatMap((n) => [n, n + "Capture"]),
);

// The priority of the event being dispatched (true = discrete), as React sets
// it for the duration of its listeners.
let dispatchPriority = null;

function makeEvent(native, fields) {
  let stopped = false;
  let prevented = false;
  const own = {
    nativeEvent: native,
    currentTarget: null,
    isDefaultPrevented: () => native.defaultPrevented || prevented,
    isPropagationStopped: () => stopped,
    stopPropagation() {
      stopped = true;
      native.stopPropagation();
    },
    preventDefault() {
      prevented = true;
      native.preventDefault();
    },
    persist() {},
    isPersistent: () => true,
    ...fields,
  };
  return new Proxy(native, {
    get(t, k) {
      if (k in own) return own[k];
      const v = Reflect.get(t, k, t);
      return typeof v === "function" ? v.bind(t) : v;
    },
    set(t, k, v) {
      own[k] = v;
      return true;
    },
    has: (t, k) => k in own || k in t,
  });
}

function runListeners(event, listeners, native) {
  const prev = dispatchPriority;
  dispatchPriority = DISCRETE.has(native.type);
  try {
    for (const [inst, fn] of listeners) {
      if (event.isPropagationStopped()) break;
      event.currentTarget = inst.dom;
      fn(event);
    }
  } finally {
    event.currentTarget = null;
    dispatchPriority = prev;
  }
}

function closestInst(node) {
  for (let n = node; n; n = n.parentNode) {
    const i = n.__inst;
    if (i && i.mounted) return typeof i.type === "string" ? i : hostParent(i);
  }
  return null;
}

// The nearest host-component ancestor in the component tree (out of portals).
function hostParent(inst) {
  for (let p = inst.parent; p; p = p.parent) {
    if (typeof p.type === "string") return p;
    if (p.type === ROOT) return null;
  }
  return null;
}

function containerOf(inst) {
  for (let p = inst; p; p = p.parent) {
    if (p.type === PORTAL) return p.container;
    if (p.type === ROOT) return p.el;
  }
  return null;
}

function handlerOf(inst, name) {
  const fn = inst.props[name];
  if (typeof fn !== "function") return null;
  const t = inst.type;
  if (
    inst.props.disabled &&
    MOUSE_PROPS.has(name) &&
    (t === "button" || t === "input" || t === "select" || t === "textarea")
  )
    return null;
  return fn;
}

function dispatch(container, native, capture, targetOnly) {
  const name = PROP[native.type];
  if (!name) return;
  const target = closestInst(native.target);
  if (!target || containerOf(target) !== container) return;
  const prop = capture ? name + "Capture" : name;
  const listeners = [];
  for (let i = target; i; i = targetOnly ? null : hostParent(i)) {
    const fn = handlerOf(i, prop);
    if (fn) listeners.push([i, fn]);
  }
  if (capture) listeners.reverse();
  if (!listeners.length) return;
  const type = native.type === "focusin" ? "focus" : native.type === "focusout" ? "blur" : native.type;
  let t = native.target;
  if (t && t.nodeType === 3) t = t.parentNode;
  runListeners(makeEvent(native, { type, target: t }), listeners, native);
}

function listenTo(container) {
  if (container.__ouiListening) return;
  container.__ouiListening = true;
  for (const type in PROP) {
    if (!NON_DELEGATED.has(type)) {
      container.addEventListener(
        type,
        (e) => dispatch(container, e, false, false),
        PASSIVE_EVENTS.has(type) ? { passive: true } : false,
      );
    }
    container.addEventListener(
      type,
      (e) => dispatch(container, e, true, false),
      PASSIVE_EVENTS.has(type) ? { capture: true, passive: true } : true,
    );
  }
  listenEnterLeave();
}

function listenNonDelegated(dom, type) {
  const key = "__ouiOn" + type;
  if (dom[key]) return;
  dom[key] = true;
  dom.addEventListener(type, (e) => {
    const inst = dom.__inst;
    if (inst && inst.mounted) dispatch(containerOf(inst), e, false, type === "scroll" || type === "scrollend");
  });
}

// onMouseEnter/Leave and onPointerEnter/Leave, from over/out events as React's
// EnterLeaveEventPlugin computes them: leave from the node left up to the
// common ancestor, then enter down to the node entered (portals count as
// children of their parent component). Upstream the whole page is one React
// tree, so an over/out whose other end is outside every island is handled as
// coming from (or going to) a node with no enter/leave props.
let enterLeaveListening = false;
function listenEnterLeave() {
  if (enterLeaveListening || typeof document === "undefined") return;
  enterLeaveListening = true;
  for (const [type, prefix, out] of [
    ["mouseout", "Mouse", true],
    ["mouseover", "Mouse", false],
    ["pointerout", "Pointer", true],
    ["pointerover", "Pointer", false],
  ])
    document.addEventListener(type, (e) => enterLeave(e, prefix, out));
}

function enterLeave(native, prefix, isOut) {
  let from;
  let to;
  if (isOut) {
    from = closestInst(native.target);
    to = native.relatedTarget ? closestInst(native.relatedTarget) : null;
  } else {
    if (native.relatedTarget) return; // the matching out event handled it
    from = null;
    to = closestInst(native.target);
  }
  if (from === to) return;
  const ancestors = (i) => {
    const a = [];
    for (; i; i = hostParent(i)) a.push(i);
    return a;
  };
  const fromPath = ancestors(from);
  const toPath = ancestors(to);
  const toSet = new Set(toPath);
  const common = fromPath.find((i) => toSet.has(i)) || null;
  const leave = [];
  for (const i of fromPath) {
    if (i === common) break;
    const fn = handlerOf(i, "on" + prefix + "Leave");
    if (fn) leave.push([i, fn]);
  }
  const enter = [];
  for (const i of toPath) {
    if (i === common) break;
    const fn = handlerOf(i, "on" + prefix + "Enter");
    if (fn) enter.unshift([i, fn]);
  }
  const fromNode = from ? from.dom : window;
  const toNode = to ? to.dom : window;
  const lower = prefix.toLowerCase();
  if (leave.length)
    runListeners(
      makeEvent(native, { type: lower + "leave", target: fromNode, relatedTarget: toNode }),
      leave,
      native,
    );
  if (enter.length)
    runListeners(
      makeEvent(native, { type: lower + "enter", target: toNode, relatedTarget: fromNode }),
      enter,
      native,
    );
}

// Roots.

function renderRoot(root) {
  root.lanes = false;
  dirty.delete(root);
  const vnode = root.pendingVnode;
  const el = root.el;
  const adopt = () => {
    adoptEl = el;
    root.children = reconcile(root, root.children, normalizeChildren(vnode), null);
    adoptEl = null;
  };
  if (root.first) adopt();
  else root.children = reconcile(root, root.children, normalizeChildren(vnode), null);
  root.first = false;
  const nodes = [];
  for (const c of root.children) domNodes(c, nodes);
  if (nodes.length && nodes[0] !== el) {
    // The outermost element changed type (e.g. skeleton -> chart): mount
    // the new tree afresh onto the same placeholder.
    for (const c of root.children) {
      markDead(c);
      (root.deletions || (root.deletions = [])).push(c);
    }
    flag(root);
    root.children = [];
    adopt();
  }
  if (nodes.length) el.removeAttribute("hidden");
  else {
    // Rendered nothing (upstream returns null): keep an empty, hidden placeholder.
    for (const a of Array.from(el.attributes))
      if (!a.name.startsWith("data-oui")) el.removeAttribute(a.name);
    while (el.firstChild) el.removeChild(el.firstChild);
    el.setAttribute("hidden", "");
    root.first = true;
  }
}

/**
 * Render `vnode` with `el` as its outermost host element (adopted, not
 * created). `root.render(vnode)` schedules an update as React's does (in a
 * task, or in a microtask during a discrete event or flushSync);
 * `root.unmount()` tears down synchronously (the adopted element itself stays
 * in the page).
 */
export function createRoot(el) {
  const root = {
    type: ROOT,
    el,
    depth: 0,
    children: [],
    parent: null,
    alive: true,
    mounted: true,
    lanes: false,
    vnode: {},
    first: true,
    pendingVnode: null,
  };
  el.__ouiAdopted = true;
  listenTo(el);
  return {
    render(vnode) {
      root.pendingVnode = vnode;
      scheduleUpdate(root, isSyncUpdate());
    },
    unmount() {
      flushSync(() => {
        root.pendingVnode = null;
        scheduleUpdate(root, true);
      });
    },
  };
}

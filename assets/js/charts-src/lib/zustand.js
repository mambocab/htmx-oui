// "zustand" (4.x) and "zustand/react/shallow" for the legend store: the
// vanilla store plus the selector hook, on top of the runtime.
import { useRef, useSyncExternalStore } from "./runtime.js";

function createStoreImpl(createState) {
  let state;
  const listeners = new Set();
  const setState = (partial, replace) => {
    const nextState = typeof partial === "function" ? partial(state) : partial;
    if (!Object.is(nextState, state)) {
      const previousState = state;
      state = (replace != null ? replace : typeof nextState !== "object" || nextState === null)
        ? nextState
        : Object.assign({}, state, nextState);
      listeners.forEach((listener) => listener(state, previousState));
    }
  };
  const getState = () => state;
  const subscribe = (listener) => {
    listeners.add(listener);
    return () => listeners.delete(listener);
  };
  const api = { setState, getState, getInitialState: () => initialState, subscribe };
  const initialState = (state = createState(setState, getState, api));
  return api;
}

const identity = (s) => s;

/** zustand `create`: a hook bound to a vanilla store (with the api attached). */
export function create(createState) {
  const api = createStoreImpl(createState);
  const useBoundStore = (selector = identity) =>
    useSyncExternalStore(api.subscribe, () => selector(api.getState()));
  Object.assign(useBoundStore, api);
  return useBoundStore;
}

export function shallow(objA, objB) {
  if (Object.is(objA, objB)) return true;
  if (typeof objA !== "object" || objA === null || typeof objB !== "object" || objB === null) {
    return false;
  }
  const keysA = Object.keys(objA);
  if (keysA.length !== Object.keys(objB).length) return false;
  for (const keyA of keysA) {
    if (!Object.prototype.hasOwnProperty.call(objB, keyA) || !Object.is(objA[keyA], objB[keyA])) {
      return false;
    }
  }
  return true;
}

/** zustand/react/shallow `useShallow` */
export function useShallow(selector) {
  const prev = useRef();
  return (state) => {
    const next = selector(state);
    return shallow(prev.current, next) ? prev.current : (prev.current = next);
  };
}

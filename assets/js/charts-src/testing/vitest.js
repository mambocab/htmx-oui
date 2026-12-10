// Minimal vitest-compatible shim over node:test so upstream's unit tests run
// unchanged under `node --test` (only the matchers those tests use).
import assert from "node:assert/strict";
import { afterEach as nodeAfterEach, describe as nodeDescribe, it as nodeIt } from "node:test";

function format(name, args) {
  let i = 0;
  return name
    .replace(/%[sdijfo#%]/g, (m) => (m === "%%" ? "%" : m === "%#" ? "" : String(JSON.stringify(args[i++]))))
    .replace(/\$([a-zA-Z_][\w.]*)/g, (m, k) => (args[0] && typeof args[0] === "object" && k in args[0] ? JSON.stringify(args[0][k]) : m));
}
const withEach = (fn) => {
  fn.each = (table) => (name, body) =>
    table.forEach((row, n) => {
      const args = Array.isArray(row) ? row : [row];
      fn(`${format(name, args)} [${n}]`, () => body(...args));
    });
  return fn;
};
export const describe = withEach((...a) => nodeDescribe(...a));
export const it = withEach((...a) => nodeIt(...a));
export const test = it;
export const afterEach = nodeAfterEach;

const spies = [];
export const vi = {
  spyOn(obj, name) {
    const orig = obj[name];
    const spy = (...args) => { spy.mock.calls.push(args); return spy._impl ? spy._impl(...args) : orig.apply(obj, args); };
    spy.mock = { calls: [] };
    spy._impl = null;
    spy.mockImplementation = (fn) => { spy._impl = fn; return spy; };
    spy.mockRestore = () => { obj[name] = orig; };
    obj[name] = spy;
    spies.push(spy);
    return spy;
  },
  fn(impl) {
    const f = (...args) => { f.mock.calls.push(args); return impl ? impl(...args) : undefined; };
    f.mock = { calls: [] };
    return f;
  },
  restoreAllMocks() { while (spies.length) spies.pop().mockRestore(); },
};

const near = (a, b, digits = 2) => Math.abs(a - b) < Math.pow(10, -digits) / 2;

function matchObject(actual, expected) {
  if (expected === null || typeof expected !== "object") return Object.is(actual, expected) || isDeepStrictEqual(actual, expected);
  if (actual === null || typeof actual !== "object") return false;
  if (Array.isArray(expected)) {
    return Array.isArray(actual) && actual.length === expected.length && expected.every((e, i) => matchObject(actual[i], e));
  }
  return Object.keys(expected).every((k) => matchObject(actual[k], expected[k]));
}
function isDeepStrictEqual(a, b) {
  try { assert.deepStrictEqual(a, b); return true; } catch { return false; }
}
// toEqual ignores undefined properties, like vitest.
function stripUndefined(v) {
  if (Array.isArray(v)) return v.map(stripUndefined);
  if (v && typeof v === "object" && Object.getPrototypeOf(v) === Object.prototype) {
    const o = {};
    for (const [k, x] of Object.entries(v)) if (x !== undefined) o[k] = stripUndefined(x);
    return o;
  }
  return v;
}

function matchers(actual, negate) {
  const check = (ok, msg) => {
    if (negate ? ok : !ok) assert.fail((negate ? "not " : "") + msg);
  };
  const show = (v) => { try { return JSON.stringify(v); } catch { return String(v); } };
  return {
    toBe: (e) => check(Object.is(actual, e), `expected ${show(actual)} to be ${show(e)}`),
    toEqual: (e) => check(isDeepStrictEqual(stripUndefined(actual), stripUndefined(e)), `expected ${show(actual)} to equal ${show(e)}`),
    toStrictEqual: (e) => check(isDeepStrictEqual(actual, e), `expected ${show(actual)} to strictly equal ${show(e)}`),
    toBeCloseTo: (e, d) => check(near(actual, e, d), `expected ${actual} to be close to ${e}`),
    toBeLessThan: (e) => check(actual < e, `expected ${actual} < ${e}`),
    toBeLessThanOrEqual: (e) => check(actual <= e, `expected ${actual} <= ${e}`),
    toBeGreaterThan: (e) => check(actual > e, `expected ${actual} > ${e}`),
    toBeGreaterThanOrEqual: (e) => check(actual >= e, `expected ${actual} >= ${e}`),
    toContain: (e) => check(actual.includes(e), `expected ${show(actual)} to contain ${show(e)}`),
    toHaveLength: (n) => check(actual.length === n, `expected length ${actual.length} to be ${n}`),
    toMatchObject: (e) => check(matchObject(actual, e), `expected ${show(actual)} to match ${show(e)}`),
    toHaveProperty: (k, v) => check(actual != null && k in Object(actual) && (v === undefined || isDeepStrictEqual(actual[k], v)), `expected ${show(actual)} to have property ${k}`),
    toBeDefined: () => check(actual !== undefined, `expected value to be defined`),
    toBeUndefined: () => check(actual === undefined, `expected ${show(actual)} to be undefined`),
    toBeNull: () => check(actual === null, `expected ${show(actual)} to be null`),
    toBeTruthy: () => check(!!actual, `expected ${show(actual)} to be truthy`),
    toBeFalsy: () => check(!actual, `expected ${show(actual)} to be falsy`),
    toBeNaN: () => check(Number.isNaN(actual), `expected ${show(actual)} to be NaN`),
    toMatch: (re) => check(typeof re === "string" ? actual.includes(re) : re.test(actual), `expected ${show(actual)} to match ${re}`),
    toThrow: () => { let threw = false; try { actual(); } catch { threw = true; } check(threw, "expected function to throw"); },
    toHaveBeenCalled: () => check(actual.mock.calls.length > 0, "expected spy to have been called"),
    toHaveBeenCalledOnce: () => check(actual.mock.calls.length === 1, `expected one call, got ${actual.mock.calls.length}`),
    toHaveBeenCalledTimes: (n) => check(actual.mock.calls.length === n, `expected ${n} calls, got ${actual.mock.calls.length}`),
  };
}

export function expect(actual) {
  const m = matchers(actual, false);
  m.not = matchers(actual, true);
  return m;
}

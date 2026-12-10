// Drop-in replacement for `refractor/all` (used by react-syntax-highlighter's Prism build) that
// registers languages on first use instead of all ~300 at load. The table comes from
// scripts/prism-lazy.mjs, which also verifies at build time that the result is identical to
// refractor/all (grammars, aliases, hooks, highlight output).
//
// - `preload`: every language that adds a Prism hook (hooks are global), plus what they need,
//   registered in refractor/all's order before anything is highlighted or registered, so hooks
//   match the eager registry exactly whenever they can run. (Deferred to first use: it is most
//   of the registry's cost, and markdown without code never needs it.)
// - `closures[name]`: the languages (indexes into refractor/all's order) to register, in order,
//   so that `name`'s grammar equals the eager one: its dependencies, everything that modifies it
//   (e.g. js-templates / js-extras / jsdoc modify javascript), recursively.
// - `hide[i]`: names language i probed while they did not exist yet in refractor/all; if they
//   exist already here, they are hidden while i registers.
// Unregistered names are non-enumerable accessors on `refractor.languages`, so any lookup
// (refractor.highlight, markdown's fenced code, js-templates' embedded languages) registers them.
import { refractor } from "refractor/core";
import { syntaxes } from "prism-lazy:syntaxes";
import table from "prism-lazy:table";

const langs = refractor.languages;
const hasOwn = (o, k) => Object.prototype.hasOwnProperty.call(o, k);
let stubs = [];

function unstub() {
  for (const n of stubs) {
    const d = Object.getOwnPropertyDescriptor(langs, n);
    if (d && d.get) delete langs[n];
  }
  stubs = [];
}

function stub() {
  for (const n in table.closures) {
    if (hasOwn(langs, n)) continue;
    Object.defineProperty(langs, n, {
      configurable: true,
      enumerable: false,
      get() {
        ensure(n);
        return langs[n];
      },
      set(v) {
        Object.defineProperty(langs, n, { value: v, writable: true, enumerable: true, configurable: true });
      },
    });
    stubs.push(n);
  }
}

function registerAll(list) {
  unstub();
  try {
    for (const i of list) {
      const s = syntaxes[i];
      if (hasOwn(langs, s.displayName)) continue;
      const hidden = [];
      for (const n of table.hide[i] || []) {
        if (hasOwn(langs, n)) {
          hidden.push([n, langs[n]]);
          delete langs[n];
        }
      }
      try {
        refractor.register(s);
      } finally {
        for (const [n, v] of hidden) langs[n] = v;
      }
    }
  } finally {
    stub();
  }
}

let preloaded = false;
function preload() {
  if (!preloaded) {
    preloaded = true;
    registerAll(table.preload);
  }
}

function ensure(name) {
  preload();
  registerAll(table.closures[name]);
  const d = Object.getOwnPropertyDescriptor(langs, name);
  if (!d || d.get) throw new Error("prism-lazy: registering " + name + " did not define it");
}

stub();

const highlight = refractor.highlight;
refractor.highlight = function (value, language) {
  preload();
  return highlight.call(this, value, language);
};

const listLanguages = refractor.listLanguages;
refractor.listLanguages = function () {
  preload();
  registerAll(syntaxes.map((_, i) => i));
  return listLanguages.call(this);
};

export { refractor };

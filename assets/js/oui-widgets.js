// htmx-oui widget runtime (ADR 0010). Loaded after the core scripts, before the libraries
// vendor.json lists and the widget scripts, on pages that use a widget.
//
// A widget script registers itself:
//
//   OUI.widget("Name", {
//     mount(el, props, api) {},      // el: the island <div>; render into it
//     update(el, props, api) {},     // optional: new props (a file edit, a $binding change...)
//     unmount(el) {},                // optional: the island left the page
//   });
//
// Without update, new props remount the widget. api:
//   api.lib(name)         a global a library from vendor.json defined (e.g. api.lib("Chart")); throws if absent
//   api.action(prop, msg) fire the action prop `prop` (an @ToAssistant/@Set/... plan, run on the server
//                         like a Button's action; msg is the user message, as triggerAction's)
//   api.set(prop, value)  write a $binding prop (two-way binding, like an input's value)
//   api.streaming         true while the program is streaming (interaction is ignored then)
//   api.props()           the current props
//   api.theme()           {mode, tokens}, as upstream's useTheme(): mode is "light" or "dark", tokens the
//                         theme the page uses in that mode (upstream's default theme merged with the
//                         daemon's --theme overrides; keys as upstream's, e.g. tokens.textBrand)
//
// When the mode changes (--mode system and the OS setting switches), every mounted widget gets
// update(el, props, api) with its current props, as a component that calls useTheme() renders
// again; api.theme() then returns the new mode. Without update, the widget remounts.
//
// Go emits <div data-oui-island="widget" data-oui-widget="Name" data-oui-props="{...}">; oui.js keeps
// the morph out of islands and dispatches "oui:island-update" when their data-oui-* changes.
(function () {
  "use strict";
  var defs = {};
  var mounted = new Set();

  function readProps(el) {
    try { return JSON.parse(el.getAttribute("data-oui-props") || "{}") || {}; } catch (e) { return {}; }
  }

  // Theme (ADR 0012): the page carries upstream's default theme for the modes it can show
  // (#oui-theme-defaults) and the custom overrides (#oui-theme, when --theme sets any).
  var themes = null;
  function readJSON(id) {
    var n = document.getElementById(id);
    if (!n) return {};
    try { return JSON.parse(n.textContent) || {}; } catch (e) { return {}; }
  }
  function tokensFor(mode) {
    if (!themes) {
      var d = readJSON("oui-theme-defaults"), o = readJSON("oui-theme");
      themes = {};
      ["light", "dark"].forEach(function (m) {
        themes[m] = Object.freeze(Object.assign({}, d[m] || {}, o[m] || {}));
      });
    }
    return themes[mode];
  }
  var darkQuery = typeof matchMedia === "function" ? matchMedia("(prefers-color-scheme: dark)") : null;
  // As useThemeModePreference: a pinned mode (data-openui-theme), else the browser's.
  function currentMode() {
    var m = document.documentElement.getAttribute("data-openui-theme");
    if (m === "light" || m === "dark") return m;
    return darkQuery && darkQuery.matches ? "dark" : "light";
  }
  function theme() {
    var m = currentMode();
    return { mode: m, tokens: tokensFor(m) };
  }

  function makeAPI(el) {
    return {
      lib: function (name) {
        var v = window[name];
        if (v === undefined) throw new Error("htmx-oui: library global " + name + " is not loaded (list its script in vendor.json)");
        return v;
      },
      action: function (prop, message) {
        window.OUI.send(el, "action", undefined, { prop: String(prop), message: message == null ? "" : String(message) });
      },
      set: function (prop, value) {
        window.OUI.send(el, "set", "j:" + JSON.stringify(value === undefined ? null : value), { prop: String(prop) });
      },
      get streaming() { return el.hasAttribute("data-oui-streaming"); },
      props: function () { return readProps(el); },
      theme: theme,
    };
  }

  // missing: no script registered the widget; otherwise mount or update threw.
  function fail(el, name, err, missing) {
    if (window.console) console.error("htmx-oui: widget " + name + ":", err);
    el.__ouiIslandError = name + ": " + (err && err.message ? err.message : String(err));
    if (window.OUI.reportError) window.OUI.reportError({ kind: "island", message: el.__ouiIslandError, component: name, path: el.getAttribute("data-oui-path") || "" });
    // The person sees that it failed; the cause goes to `htmx-oui status` (above).
    var box = document.createElement("div");
    box.setAttribute("role", "alert");
    box.style.cssText = "font: var(--openui-text-body-sm); color: var(--openui-text-danger-primary);" +
      " border: 1px solid var(--openui-border-default); border-radius: var(--openui-radius-m); padding: var(--openui-space-s)";
    box.textContent = missing ? name + " is not available on this page." : name + " could not be drawn.";
    el.replaceChildren(box);
  }

  function mount(el) {
    var name = el.getAttribute("data-oui-widget") || "";
    var def = Object.prototype.hasOwnProperty.call(defs, name) ? defs[name] : null;
    var st = { name: name, def: def, api: makeAPI(el), failed: false };
    el.__ouiIslandError = null;
    el.__ouiWidget = st;
    mounted.add(el);
    if (!def) { st.failed = true; fail(el, name, "no script registered this widget", true); return; }
    try { def.mount(el, readProps(el), st.api); } catch (e) { st.failed = true; fail(el, name, e); }
  }

  function unmount(el) {
    var st = el.__ouiWidget;
    if (!st) return;
    mounted.delete(el);
    el.__ouiWidget = null;
    if (st.def && st.def.unmount && !st.failed) {
      try { st.def.unmount(el); } catch (e) { if (window.console) console.error(e); }
    }
    if (el.isConnected) el.replaceChildren();
  }

  function update(el) {
    var st = el.__ouiWidget;
    if (!st) { mount(el); return; }
    if (st.name !== el.getAttribute("data-oui-widget") || !st.def || st.failed || !st.def.update) {
      unmount(el);
      mount(el);
      return;
    }
    try { st.def.update(el, readProps(el), st.api); } catch (e) { st.failed = true; fail(el, st.name, e); }
  }

  function init(el) {
    if (el.__ouiWidgetBound) return;
    el.__ouiWidgetBound = true;
    el.addEventListener("oui:island-update", function () { update(el); });
    mount(el);
  }

  // Islands that leave the page unmount. idiomorph may move a node (remove, then insert), so
  // check after the mutation settles.
  new MutationObserver(function (records) {
    if (!mounted.size) return;
    var gone = false;
    for (var i = 0; i < records.length && !gone; i++) gone = records[i].removedNodes.length > 0;
    if (!gone) return;
    queueMicrotask(function () {
      mounted.forEach(function (el) { if (!el.isConnected) { el.__ouiWidgetBound = false; unmount(el); } });
    });
  }).observe(document.documentElement, { childList: true, subtree: true });

  // A mode change draws every mounted widget again with its current props.
  var shownMode = currentMode();
  function modeChanged() {
    var m = currentMode();
    if (m === shownMode) return;
    shownMode = m;
    Array.from(mounted).forEach(function (el) { if (el.isConnected) update(el); });
  }
  if (darkQuery) {
    if (darkQuery.addEventListener) darkQuery.addEventListener("change", modeChanged);
    else if (darkQuery.addListener) darkQuery.addListener(modeChanged);
  }
  new MutationObserver(modeChanged).observe(document.documentElement, { attributes: true, attributeFilter: ["data-openui-theme"] });

  window.OUI.widget = function (name, def) {
    if (!def || typeof def.mount !== "function") throw new Error("OUI.widget(" + name + "): mount(el, props, api) is required");
    defs[name] = def;
    // A widget registered after its islands mounted (script order) mounts them now.
    mounted.forEach(function (el) {
      var st = el.__ouiWidget;
      if (st && st.name === name && !st.def) { unmount(el); mount(el); }
    });
  };
  window.OUIWidgets = { mount: init, update: update, unmount: unmount };
  window.OUI.behavior('[data-oui-island="widget"]', init);
})();

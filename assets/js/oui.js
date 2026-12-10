// htmx-oui client core. Everything a page does goes through htmx requests to the session; this
// file only adds what htmx can't express declaratively (ADR 0002, formal/SessionSync.tla):
//   - send the event kind and the field value with each request,
//   - stamp requests with the shown version and drop responses/pushes older than the shown one,
//   - stamp each event with the source generation of the render it came from (X-Oui-Gen), so
//     the server can drop a click on a button an agent's file edit has since replaced,
//   - replace (not morph) a stateful node whose component instance changed (data-oui-inst),
//   - report script errors and island mount status to the session (POST /client-error),
//   - never let a morph overwrite a field whose edits the server hasn't acknowledged,
//   - behaviors that upstream gets from Radix (registered by oui-behaviors.js),
//   - with the daemon's --mode system, follow the browser's color scheme (docs/adr/0012),
//   - on pages of a daemon started with HTMX_OUI_TRACE, log the steps formal/SessionSync.tla
//     names (formal/trace-check.sh); off otherwise.
(function () {
  "use strict";
  var root = function () { return document.getElementById("root"); };

  // htmx parses every swap with Document.parseHTMLUnsafe where the browser has it. Some
  // Chromium versions (153 among them) drop comments there, among them the <!-- --> the server
  // puts between adjacent text nodes (internal/dom textSep), so a live update joined the text
  // React keeps apart (a metric's "-", "7", "%") and could be a pixel narrower or wider.
  // There, htmx falls back to DOMParser, which keeps them.
  try {
    var phu = Document.parseHTMLUnsafe;
    if (phu && phu.call(Document, "<p>a<!-- -->b</p>").body.firstChild.childNodes.length !== 3) delete Document.parseHTMLUnsafe;
  } catch (e) {}

  // The page's SSE stream (sse-connect="/sse?s=VIEW&t=CRED") goes through one SharedWorker
  // per browser (assets/js/sse-worker.js, docs/adr/0008 "One stream per browser"): a browser
  // allows 6 connections per host, and a stream per tab would leave a 7th tab unable to load.
  // This object stands in for the EventSource the htmx SSE extension opens.
  if (window.htmx && window.SharedWorker && !window.__ouiOwnStream) {
    var worker = null;
    window.htmx.createEventSource = function (url) {
      var q = new URL(url, location.href).searchParams;
      var src = new EventTarget(), key = Math.random().toString(36).slice(2) + Date.now().toString(36);
      src.url = url;
      src.readyState = 0;
      src.withCredentials = false;
      src.onopen = src.onerror = src.onmessage = null;
      if (!worker) {
        worker = new SharedWorker("/assets/js/sse-worker.js", { name: "oui-sse" });
        worker.port.start();
      }
      var port = worker.port;
      var open = function () { port.postMessage({ op: "open", key: key, s: q.get("s"), t: q.get("t") }); };
      var onMsg = function (m) {
        var d = m.data || {};
        if (d.key !== key || src.readyState === 2) return;
        if (d.type === "open") {
          src.readyState = 1;
          var o = new Event("open");
          if (src.onopen) src.onopen(o);
          src.dispatchEvent(o);
        } else if (d.type === "error") {
          src.readyState = 0;
          var er = new Event("error");
          if (src.onerror) src.onerror(er);
          src.dispatchEvent(er);
        } else if (d.type === "event") {
          var ev = new MessageEvent(d.event, { data: d.data, lastEventId: d.id, origin: location.origin });
          if (d.event === "message" && src.onmessage) src.onmessage(ev);
          src.dispatchEvent(ev);
        }
      };
      port.addEventListener("message", onMsg);
      src.close = function () {
        if (src.readyState === 2) return;
        src.readyState = 2;
        port.removeEventListener("message", onMsg);
        port.postMessage({ op: "close", key: key });
      };
      // A page leaving (or entering the back/forward cache) lets go of its view; one coming
      // back from that cache takes it again.
      addEventListener("pagehide", function () { if (src.readyState !== 2) port.postMessage({ op: "close", key: key }); });
      addEventListener("pageshow", function (e) { if (e.persisted && src.readyState !== 2) open(); });
      open();
      return src;
    };
  }

  // Trace log: <body data-oui-trace> (only a tracing daemon sets it). Each step is posted to
  // /trace with a synchronous request, so the daemon's log has it before the step's effects
  // (the request it sends, the next step) can be logged: the log is in causal order. Values
  // are hashed. Off, trace() returns at once.
  var traceOn = null, traceN = 0, traceReq = 0, traced = {}, retryNow = false;
  function tracing() {
    if (traceOn === null && document.body) traceOn = document.body.hasAttribute("data-oui-trace");
    return traceOn === true;
  }
  function hashValue(v) {
    var h = 0x811c9dc5, t = String(v);
    for (var i = 0; i < t.length; i++) { h ^= t.charCodeAt(i); h = Math.imul(h, 0x01000193) >>> 0; }
    return ("0000000" + h.toString(16)).slice(-8);
  }
  function handlerId(el) {
    try { var v = el && el.getAttribute && JSON.parse(el.getAttribute("hx-vals") || "null"); return v && v.h || ""; } catch (x) { return ""; }
  }
  // The fields the user edited, by handler id: their value and pending count now.
  function fieldState() {
    var vals = {}, pend = {};
    for (var h in traced) {
      var el = traced[h];
      if (!el.isConnected) {
        el = null;
        var all = document.querySelectorAll("[hx-vals]");
        for (var i = 0; i < all.length; i++) if (handlerId(all[i]) === h) { el = all[i]; break; }
        if (!el) continue;
        traced[h] = el;
      }
      vals[h] = hashValue(fieldValue(el));
      pend[h] = pending.get(el) || 0;
    }
    return { vals: vals, pend: pend };
  }
  function trace(e, f) {
    if (!tracing()) return;
    var h;
    try { h = JSON.parse(document.body.getAttribute("hx-headers") || "null"); } catch (x) { return; }
    if (!h) return;
    f.e = e; f.n = ++traceN;
    try {
      var x = new XMLHttpRequest();
      x.open("POST", "/trace", false);
      for (var k in h) x.setRequestHeader(k, h[k]);
      x.setRequestHeader("Content-Type", "application/json");
      x.send(JSON.stringify(f));
    } catch (err) {}
  }

  // <html data-oui-mode> is the mode the server rendered text leaves in, on pages that follow
  // the browser's prefers-color-scheme. As upstream's useThemeModePreference in "system": set
  // color-scheme on <html> to the browser's mode, now and when it changes; the tokens follow
  // through openui.css. The server renders the view again in the browser's mode when it
  // differs (an event on the page's request queue).
  var darkQuery = window.matchMedia ? window.matchMedia("(prefers-color-scheme: dark)") : null;
  var modeSent = null;
  function systemMode() { return darkQuery && darkQuery.matches ? "dark" : "light"; }
  function followMode() {
    var html = document.documentElement;
    if (!html.hasAttribute("data-oui-mode")) return;
    var m = systemMode();
    html.style.colorScheme = m;
    if (modeSent === null) modeSent = html.getAttribute("data-oui-mode");
    if (m === modeSent || !document.body || !root() || !window.htmx || isStandalone()) return;
    modeSent = m;
    window.htmx.ajax("POST", "/ev", { source: root(), values: { k: "mode", v: m } });
  }
  followMode();
  document.addEventListener("DOMContentLoaded", followMode);
  if (darkQuery) {
    if (darkQuery.addEventListener) darkQuery.addEventListener("change", followMode);
    else if (darkQuery.addListener) darkQuery.addListener(followMode);
  }
  var shown = 0, shownGen = 0;
  document.addEventListener("DOMContentLoaded", function () {
    if (!tracing()) return;
    initShown();
    trace("load", { ver: shown, gen: shownGen });
  });
  function initShown() {
    if (!document.body) return;
    shown = Math.max(shown, Number(document.body.getAttribute("data-oui-version") || "0"));
    if (!shownGen) shownGen = Number(document.body.getAttribute("data-oui-gen") || "0");
  }
  var pending = new WeakMap(); // element -> unacked edit count

  function setShown(v, g) {
    initShown();
    if (v > shown) {
      shown = v; document.body.setAttribute("data-oui-version", String(v));
      if (g) { shownGen = g; document.body.setAttribute("data-oui-gen", String(g)); }
    }
  }
  // The generation an event belongs to is the one shown when the user acted, not when the
  // (possibly queued) request is sent: stamp native events in the capture phase.
  ["click", "input", "change", "keydown", "submit", "focus", "blur"].forEach(function (t) {
    document.addEventListener(t, function (e) { initShown(); if (e.__ouiGen === undefined) e.__ouiGen = shownGen; }, true);
  });
  // Likewise the value an input event sends is the field's value when the user typed, not when
  // the queued request goes out (after a later click, it may hold keys typed after that click).
  document.addEventListener("input", function (e) {
    var t = e.target;
    if (e.__ouiValue === undefined && t && t.matches && t.matches("input,textarea")) e.__ouiValue = fieldValue(t);
  }, true);
  function dirty(el) { return (pending.get(el) || 0) > 0; }

  // Requests wait in one queue (hx-sync="#root:queue all"). An input request followed in the
  // queue by an input request from the same field is not sent: the later one carries a newer
  // value and nothing else sits between them. Typing a sentence while a render is slow then
  // costs a few requests instead of one per key. queued holds the requests htmx has queued or
  // is sending, in order; htmx:confirm fires again when it takes a request off the queue.
  // A field edit counts as unacknowledged from the moment it is queued, so a render that lands
  // while it waits does not reset the field.
  var queued = [];
  function queuedIndex(ev, el) {
    for (var i = 0; i < queued.length; i++) if (queued[i].ev === ev && queued[i].el === el) return i;
    return -1;
  }
  function isEdit(ev) { return !!(ev && ev.type && /^(oui-)?(input|change)$/.test(ev.type)); }
  document.addEventListener("htmx:confirm", function (e) {
    var d = e.detail;
    if (queuedIndex(d.triggeringEvent, d.elt) >= 0) return;
    var q = { ev: d.triggeringEvent, el: d.elt, field: false, id: ++traceReq };
    var took = false;
    if (isEdit(q.ev) && !isStandalone()) {
      q.field = true; pending.set(q.el, (pending.get(q.el) || 0) + 1);
      // A newer edit of a field whose last edit failed to send carries its value: it takes
      // over from the retry (after counting, so the field stays pending throughout).
      var r = retries.get(q.el);
      if (r) { retries.delete(q.el); clearTimeout(r.timer); release(r.cfg); took = true; }
    }
    queued.push(q);
    if (tracing()) {
      var ev = q.ev, hid = handlerId(q.el), v = null;
      if (q.field) {
        traced[hid] = q.el;
        v = ev && ev.detail && ev.detail.ouiValue !== undefined ? ev.detail.ouiValue
          : ev && ev.__ouiValue !== undefined ? ev.__ouiValue : fieldValue(q.el);
      }
      trace("queue", { q: q.id, kind: ev && ev.type ? ev.type.replace(/^oui-/, "") : "ajax", hid: hid, field: q.field,
        vh: v === null ? "" : hashValue(v), gen: Number(ev && (ev.__ouiGen || (ev.detail && ev.detail.ouiGen)) || shownGen),
        pending: q.field ? pending.get(q.el) || 0 : 0, retry: retryNow, took: took });
    }
  });
  // Takes the request for (ev, el) and the ones before it off queued. Returns whether it is
  // superseded, and whether it counted as a pending field edit.
  function dequeue(ev, el) {
    var i = queuedIndex(ev, el);
    if (i < 0) return { superseded: false, field: false };
    var q = queued[i], next = queued[i + 1];
    queued.splice(0, i + 1);
    return { field: q.field, id: q.id,
      superseded: !!(ev && ev.type === "input" && next && next.el === el && next.ev && next.ev.type === "input") };
  }

  // Field values: what the server should store for this element.
  function fieldValue(el) {
    if (el.matches("input[type=checkbox],input[type=radio]")) return el.checked ? "true" : "false";
    if ("value" in el && typeof el.value === "string") return el.value;
    return el.getAttribute("data-oui-value") || "";
  }

  document.addEventListener("htmx:configRequest", function (e) {
    var d = e.detail, el = d.elt, ev = d.triggeringEvent;
    var q = dequeue(ev, el);
    if (q.superseded) {
      if (q.field) ack(el);
      e.preventDefault();
      if (tracing()) trace("send", { q: q.id, superseded: true, pending: pending.get(el) || 0 });
      return;
    }
    initShown();
    if (tracing()) {
      d.headers["X-Oui-Trace-Req"] = String(q.id || 0);
      trace("send", { q: q.id || 0, superseded: false });
    }
    d.headers["X-Oui-Version"] = String(shown);
    var g = ev && (ev.__ouiGen || (ev.detail && ev.detail.ouiGen));
    d.headers["X-Oui-Gen"] = String(g || shownGen);
    if (ev && ev.type) d.parameters.k = ev.type.replace(/^oui-/, "");
    // A behavior's or widget's JSON value goes in j, a field's text in v: typed text starting "j:" stays text.
    if (ev && ev.detail && ev.detail.ouiJSON !== undefined) d.parameters.j = ev.detail.ouiJSON;
    else if (ev && ev.detail && ev.detail.ouiValue !== undefined) d.parameters.v = ev.detail.ouiValue;
    else if (ev && ev.type === "input" && ev.target === el && ev.__ouiValue !== undefined) d.parameters.v = ev.__ouiValue;
    else if (el && el.matches && el.matches("input,textarea,select,[data-oui-value]")) d.parameters.v = fieldValue(el);
    if (ev && ev.detail && ev.detail.ouiData) d.parameters.d = JSON.stringify(ev.detail.ouiData);
    if (q.field) d.ouiField = el;
    d.ouiReq = q.id || 0;
  });

  function ack(el) { if (el) pending.set(el, Math.max(0, (pending.get(el) || 0) - 1)); }
  // Once per request: when its answer arrives, or when it fails.
  function release(cfg) {
    if (cfg && cfg.ouiField && !cfg.ouiAcked) { cfg.ouiAcked = true; ack(cfg.ouiField); }
  }

  document.addEventListener("htmx:beforeSwap", function (e) {
    var xhr = e.detail.xhr;
    var cfg = e.detail.requestConfig;
    var v = Number(xhr && xhr.getResponseHeader("X-Oui-Version") || "0");
    initShown();
    if (cfg && cfg.ouiField) backoff.delete(cfg.ouiField);
    release(cfg);
    openUrls(xhr && xhr.getResponseHeader("X-Oui-Open-Url"));
    var g = Number(xhr && xhr.getResponseHeader("X-Oui-Gen") || "0");
    if (v && v <= shown) {
      e.detail.shouldSwap = false;
      if (tracing()) { var fs = fieldState(); trace("swap", { q: cfg && cfg.ouiReq || 0, ver: v, gen: g, applied: false, vals: fs.vals, pend: fs.pend }); }
      return;
    }
    if (v) setShown(v, g);
    if (tracing()) {
      if (e.detail.shouldSwap) swapping = { q: cfg && cfg.ouiReq || 0, ver: v, gen: g };
      else { var fs2 = fieldState(); trace("swap", { q: cfg && cfg.ouiReq || 0, ver: v, gen: g, applied: !!v, swapped: false, vals: fs2.vals, pend: fs2.pend }); }
    }
  });
  var swapping = null, pushing = null; // a response or push being swapped (trace log)
  document.addEventListener("htmx:afterSwap", function (e) {
    if (!swapping || !e.detail.xhr) return;
    var s = swapping, fs = fieldState(); swapping = null;
    trace("swap", { q: s.q, ver: s.ver, gen: s.gen, applied: !!s.ver, vals: fs.vals, pend: fs.pend });
  });
  document.addEventListener("htmx:afterRequest", function (e) {
    var cfg = e.detail.requestConfig, xhr = e.detail.xhr;
    // A field edit that never reached the server (no connection: status 0) stays pending and
    // is sent again, with the field's value then, once the server answers (formal/
    // SessionSync.tla, a failed edit is retried): otherwise the server keeps the older value
    // and a later render resets what the user typed.
    if (cfg && cfg.ouiField && !cfg.ouiAcked && xhr && xhr.status === 0 && !isStandalone()) {
      if (tracing()) trace("fail", { q: cfg.ouiReq || 0, field: true, pending: pending.get(cfg.ouiField) || 0 });
      retryEdit(cfg);
      return;
    }
    if (tracing() && xhr && xhr.status === 0) trace("fail", { q: cfg && cfg.ouiReq || 0, field: false });
    release(cfg);
  });
  var retries = new WeakMap(); // element -> { cfg, timer, type, detail, gen }
  var retrying = [];           // elements with a retry waiting (WeakMap can't be listed)
  var backoff = new WeakMap(); // element -> delay before its next retry (ms)
  function retryEdit(cfg) {
    var el = cfg.ouiField, ev = cfg.triggeringEvent || {};
    var delay = Math.min((backoff.get(el) || 250) * 2, 5000);
    backoff.set(el, delay);
    var r = retries.get(el);
    if (r && r.cfg !== cfg) release(r.cfg); // an older failed edit of the field: this one is newer
    if (r) clearTimeout(r.timer);
    r = { cfg: cfg, type: ev.type, detail: ev.detail, gen: cfg.headers && cfg.headers["X-Oui-Gen"] };
    r.timer = setTimeout(function () { sendRetry(el); }, delay);
    retries.set(el, r);
    if (retrying.indexOf(el) < 0) retrying.push(el);
  }
  function sendRetry(el) {
    var r = retries.get(el);
    retrying = retrying.filter(function (x) { return x !== el && retries.has(x); });
    if (!r) return;
    if (!el.isConnected) { retries.delete(el); release(r.cfg); return; }
    // Again with the same kind of event; htmx:confirm counts the new request and releases
    // this one. A native input event carries the field's value now.
    var ev = r.type && r.type.indexOf("oui-") === 0
      ? new CustomEvent(r.type, { bubbles: false, detail: r.detail })
      : new Event(r.type || "input", { bubbles: true });
    ev.__ouiGen = Number(r.gen || "0") || undefined;
    retryNow = true;
    try { el.dispatchEvent(ev); } finally { retryNow = false; }
    if (retries.get(el) === r) {
      // Nothing took the request (htmx did not queue it): try later, less often.
      retryEdit(r.cfg);
    }
  }
  // The connection is back (the SSE stream reopened, the browser is online): retry now.
  function retryAll() {
    retrying.slice().forEach(function (el) {
      var r = retries.get(el);
      if (r) { clearTimeout(r.timer); sendRetry(el); }
    });
  }
  window.addEventListener("online", retryAll);
  document.addEventListener("htmx:sseOpen", retryAll);
  // @OpenUrl steps of the action, in order: a percent-encoded JSON array. Upstream's chat
  // opens a tab per step.
  function openUrls(h) {
    if (!h) return;
    var urls;
    try { urls = JSON.parse(decodeURIComponent(h)); } catch (x) { return; }
    if (!Array.isArray(urls)) return;
    urls.forEach(function (u) { if (typeof u === "string" && u) window.open(u, "_blank", "noopener,noreferrer"); });
  }

  // Pushes from the server (file reloads, query results, timers) arrive over SSE as "render"
  // events, with "<version>:<generation>" as the event id.
  document.addEventListener("htmx:sseBeforeMessage", function (e) {
    var id = String(e.detail.lastEventId || "0").split(":");
    var v = Number(id[0] || "0");
    initShown();
    if (v && v <= shown) {
      e.preventDefault();
      if (tracing()) { var fs = fieldState(); trace("push", { ver: v, gen: Number(id[1] || "0"), applied: false, vals: fs.vals, pend: fs.pend }); }
      return;
    }
    if (v) setShown(v, Number(id[1] || "0"));
    if (tracing()) pushing = { ver: v, gen: Number(id[1] || "0") };
  });
  // The server answers "gone" for a session it no longer has (it restarted, the file was
  // removed, the library changed): reload for a new session, at most once per 10 seconds.
  document.addEventListener("htmx:sseOpen", function (e) {
    var src = e.detail.source;
    if (!src || src.__ouiGone) return;
    src.__ouiGone = true;
    src.addEventListener("gone", function () {
      try {
        var k = "oui-gone:" + location.pathname;
        if (Date.now() - Number(sessionStorage.getItem(k) || "0") < 10000) return;
        sessionStorage.setItem(k, String(Date.now()));
      } catch (x) { return; }
      location.reload();
    });
    // A widgets dir changed (ADR 0010): the server closed this view and loaded new scripts.
    src.addEventListener("reload", function () { location.reload(); });
  });

  // Idiomorph appends an empty hidden "pantry" div to <html> for each morph and removes it at
  // the end. Chrome ends the typing undo step whenever a node leaves the document, so a render
  // landing mid-burst made Ctrl+Z undo only the keys typed after it; React's renders remove no
  // node there. While a text field has focus an empty pantry stays until the field loses focus.
  (function () {
    var html = document.documentElement, append = html.append, kept = [];
    function typing() {
      var a = document.activeElement;
      return !!(a && a.matches && a.matches("input, textarea, [contenteditable]"));
    }
    html.append = function (n) {
      if (arguments.length === 1 && n && n.nodeName === "DIV" && n.hidden && !n.firstChild && typing()) {
        n.remove = function () {
          if (this.firstChild || !typing()) return Element.prototype.remove.call(this);
          kept.push(this);
        };
      }
      return append.apply(this, arguments);
    };
    document.addEventListener("focusout", function () {
      var k = kept;
      kept = [];
      k.forEach(function (n) { Element.prototype.remove.call(n); });
    });
  })();

  if (window.Idiomorph) {
    var cb = window.Idiomorph.defaults.callbacks || (window.Idiomorph.defaults.callbacks = {});
    // Keep the focused field's value (the user may be typing or composing), but still morph the
    // focused element's attributes and children: Idiomorph's ignoreActiveValue would also skip the
    // children of any focused element (a just-clicked checkbox, a Select trigger).
    window.Idiomorph.defaults.ignoreActiveValue = false;
    cb.beforeAttributeUpdated = function (name, node, how) {
      if (name === "value" && node === document.activeElement && node.matches && node.matches("input,textarea")) return false;
      // React clears a style it no longer sets property by property: the attribute stays, empty
      // (when the node stays the same component's element: same component instance, and same
      // first class as before). A node React mounted fresh has no style attribute.
      if (name === "style" && how === "remove" && !localMorph && sameElement(node)) {
        if (node.getAttribute("style") !== "") node.setAttribute("style", "");
        return false;
      }
      // React sets each style property through the CSSOM, where a value the browser rejects
      // leaves the property as it was: keep the old value of such a property.
      if (name === "style" && how === "update" && !localMorph && node.__ouiNew && node.getAttribute("style") &&
          sameElement(node)) {
        node.setAttribute("style", keepRejected(node, node.__ouiNew.getAttribute("style") || ""));
        return false;
      }
      return true;
    };
    var probe = null;
    // The declarations of a style attribute the server wrote (prop:value;...); a ";" inside
    // quotes or brackets is part of its value.
    function declarations(text) {
      var out = [], start = 0, depth = 0, q = "";
      for (var i = 0; i <= text.length; i++) {
        var c = text.charAt(i);
        if (q) { if (c === "\\") i++; else if (c === q) q = ""; continue; }
        if (c === "\"" || c === "'") q = c;
        else if (c === "(" || c === "[") depth++;
        else if ((c === ")" || c === "]") && depth > 0) depth--;
        else if (i === text.length || c === ";" && depth === 0) {
          var d = text.slice(start, i), k = d.indexOf(":");
          if (k > 0) out.push([d.slice(0, k).trim(), d.slice(k + 1).trim()]);
          start = i + 1;
        }
      }
      return out;
    }
    function keepRejected(node, text) {
      var ds = declarations(text), changed = false;
      if (!probe) probe = document.createElement("div");
      for (var i = 0; i < ds.length; i++) {
        var p = ds[i][0];
        if (p.slice(0, 2) === "--") continue;
        probe.style.cssText = "";
        probe.style.setProperty(p, ds[i][1]);
        if (probe.style.getPropertyValue(p) !== "") continue;
        var old = node.style.getPropertyValue(p);
        if (old) { ds[i][1] = old; changed = true; }
      }
      if (!changed) return text;
      return ds.map(function (d) { return d[0] + ":" + d[1]; }).join(";");
    }
    // Idiomorph pairs nodes that have no id by position and tag, so a node that appears before
    // its siblings (the spinner a loading Query puts before its view) took the place of the
    // next sibling, whose whole subtree was then built anew: the focused button in it was lost.
    // React keeps a component's element while the instance lives. For a server render, each
    // element with a mount (data-oui-mount: the k-th element of that instance) gets an id for
    // the morph, in the old tree and the new, so idiomorph matches nodes of the same instance
    // and inserts the others; the ids go when the morph ends.
    function morphIds(roots) {
      var seen = {};
      function mark(el) {
        var m = el.getAttribute("data-oui-mount");
        if (m === null) return;
        seen[m] = (seen[m] || 0) + 1;
        if (!el.hasAttribute("id")) el.setAttribute("id", "oui-morph-" + m + "-" + seen[m]);
      }
      for (var i = 0; i < roots.length; i++) {
        var r = roots[i];
        if (!r || r.nodeType !== 1) continue;
        mark(r);
        var els = r.querySelectorAll("[data-oui-mount]");
        for (var j = 0; j < els.length; j++) mark(els[j]);
      }
    }
    var plainMorph = window.Idiomorph.morph;
    window.Idiomorph.morph = function (oldNode, newContent, config) {
      var inner = config && config.morphStyle === "innerHTML";
      if (localMorph || !inner || !oldNode || oldNode.nodeType !== 1 || !newContent || newContent.length === undefined) {
        return plainMorph.apply(this, arguments);
      }
      morphIds(oldNode.children);
      morphIds(newContent);
      try {
        return plainMorph.apply(this, arguments);
      } finally {
        var left = oldNode.querySelectorAll("[id^='oui-morph-']");
        for (var k = 0; k < left.length; k++) left[k].removeAttribute("id");
      }
    };
    cb.afterNodeMorphed = function (oldNode) { if (oldNode.nodeType === 1) oldNode.__ouiNew = oldNode.__ouiSameMount = null; };
    // Live pane templates (docs/adr/0011) arrive at the end of each render: keep them out of
    // #root, in the pane store.
    cb.beforeNodeAdded = function (node) {
      if (isPaneBox(node)) { absorbPanes(node); return false; }
      return true;
    };
    function firstClass(c) { return String(c || "").trim().split(/\s+/)[0]; }
    // Whether the morph keeps node as the element React would update rather than mount anew:
    // the same component instance (data-oui-mount, which the server puts on each component's
    // root; a node inside a root follows its parent, whose morph is still under way) and the
    // same first class.
    function sameElement(node) {
      return node.__ouiSameMount !== false && firstClass(node.__ouiPrevClass) === firstClass(node.getAttribute("class"));
    }
    cb.beforeNodeMorphed = function (oldNode, newNode) {
      if (oldNode.nodeType === 1) oldNode.__ouiPrevClass = oldNode.getAttribute("class");
      // Keep fields the user edited until the server has acknowledged them (TypedValueStays).
      if (oldNode.nodeType === 1 && dirty(oldNode)) return false;
      // A stateful component's node from another mount (the server remounted it: removed and
      // re-added, or a different component at its path), or a stateful node meeting a node of
      // another component: replace it, as React would, so no client state (behavior listeners and
      // observers, kept attributes, island roots) carries over. "t" marks a node a pane
      // template mounted; the server's render of that mount morphs into it.
      if (oldNode.nodeType === 1 && newNode.nodeType === 1) {
        var oi = oldNode.getAttribute("data-oui-inst"), ni = newNode.getAttribute("data-oui-inst");
        if (oi !== ni && oi !== "t" && ni !== "t" && !localMorph) { replaceNode(oldNode, newNode); return false; }
      }
      // Opaque islands (charts) are re-rendered by their own code from their data attribute.
      if (oldNode.nodeType === 1 && oldNode.hasAttribute("data-oui-island") && newNode.nodeType === 1) {
        // Something else in an island's place replaces it, so its code sees it leave the page
        // and unmounts it (a morph would turn the island's node into the new element).
        if (oldNode.getAttribute("data-oui-island") !== newNode.getAttribute("data-oui-island")) {
          replaceNode(oldNode, newNode);
          return false;
        }
        // Hand changed data-oui-* attributes (the island's input) to the island's code, which
        // re-renders in place; the morph never touches its DOM.
        var changed = false;
        var names = {};
        for (var i = 0; i < newNode.attributes.length; i++) names[newNode.attributes[i].name] = 1;
        for (var j = 0; j < oldNode.attributes.length; j++) names[oldNode.attributes[j].name] = 1;
        for (var n in names) {
          if (n.indexOf("data-oui-") !== 0) continue;
          var v = newNode.getAttribute(n);
          if (v === oldNode.getAttribute(n)) continue;
          // An island swapped in from a pane template gets its instance from the server's
          // render of the mount: not a change of its input.
          if (n !== "data-oui-inst" && n !== "data-oui-mount") changed = true;
          if (v === null) oldNode.removeAttribute(n); else oldNode.setAttribute(n, v);
        }
        if (changed) oldNode.dispatchEvent(new CustomEvent("oui:island-update", { bubbles: false }));
        return false;
      }
      if (oldNode.nodeType === 1 && window.OUI && window.OUI.preserve && window.OUI.preserve(oldNode, newNode) === false) return false;
      if (oldNode.nodeType === 1 && newNode.nodeType === 1) {
        // For the style, until afterNodeMorphed.
        oldNode.__ouiNew = newNode;
        var om = oldNode.getAttribute("data-oui-mount"), nm = newNode.getAttribute("data-oui-mount");
        oldNode.__ouiSameMount = om !== null || nm !== null ? om === nm : !oldNode.parentNode || oldNode.parentNode.__ouiSameMount !== false;
      }
      return true;
    };
  }

  // The replaced node stays until the morph is done (idiomorph continues from its next
  // sibling), then goes.
  var doomed = [];
  function replaceNode(oldNode, newNode) {
    oldNode.parentNode.insertBefore(document.importNode(newNode, true), oldNode);
    oldNode.hidden = true;
    doomed.push(oldNode);
    if (doomed.length === 1) queueMicrotask(function () {
      var d = doomed; doomed = [];
      d.forEach(function (n) { n.remove(); });
    });
  }

  // Reports to the session: script errors and island mount status (htmx-oui status)
  var errQueue = [], errSent = 0, errTimer = 0, lastIslands = "";
  function post(body) {
    var h;
    try { h = JSON.parse(document.body.getAttribute("hx-headers") || "null"); } catch (e) { return; }
    if (!h || !h["X-Oui-Session"] || !window.fetch) return;
    h["Content-Type"] = "application/json";
    try { fetch("/client-error", { method: "POST", headers: h, body: JSON.stringify(body), keepalive: true }).catch(function () {}); } catch (e) {}
  }
  // At most 100 errors per page load, sent 10 per report (the server reads 10 per report).
  function flushErrors() {
    errTimer = 0;
    post({ errors: errQueue.splice(0, 10) });
    if (errQueue.length) errTimer = setTimeout(flushErrors, 500);
  }
  function reportError(e) {
    if (errSent >= 100) return;
    errSent++;
    errQueue.push({ kind: String(e.kind || "error"), message: String(e.message || ""), source: e.source ? String(e.source) : "",
      component: e.component ? String(e.component) : "", path: e.path ? String(e.path) : "" });
    if (!errTimer) errTimer = setTimeout(flushErrors, 500);
  }
  window.addEventListener("error", function (e) {
    reportError({ kind: "error", message: e.message || (e.error && String(e.error)) || "error",
      source: (e.filename || "") + (e.lineno ? ":" + e.lineno + ":" + e.colno : "") });
  });
  window.addEventListener("unhandledrejection", function (e) {
    var r = e.reason;
    reportError({ kind: "unhandledrejection", message: r && r.message ? r.message : String(r) });
  });
  // Island status: mounted (with its size), empty (drew nothing) or error; sent when it changes.
  var islandTimer = 0;
  function reportIslands() {
    clearTimeout(islandTimer);
    islandTimer = setTimeout(function () {
      var out = [];
      document.querySelectorAll("[data-oui-island]").forEach(function (el) {
        if (out.length >= 200) return;
        var r = el.getBoundingClientRect(), kind = el.getAttribute("data-oui-island");
        out.push({ path: el.getAttribute("data-oui-path") || "", kind: kind,
          component: el.getAttribute(kind === "widget" ? "data-oui-widget" : "data-oui-chart") || "",
          status: el.__ouiIslandError ? "error" : (el.childElementCount || el.shadowRoot ? "mounted" : "empty"),
          width: Math.round(r.width), height: Math.round(r.height), error: el.__ouiIslandError ? String(el.__ouiIslandError) : "" });
      });
      var j = JSON.stringify(out);
      if (j === lastIslands) return;
      lastIslands = j;
      post({ islands: out });
    }, 400);
  }

  // Behavior registry for oui-behaviors.js, charts and widgets: init(el) runs for every matching
  // element after load and after each swap. A throwing init is reported, not fatal to the others.
  var behaviors = [];
  // U+0000, which HTML can't carry (dom.nulData): <oui-nul> marks one in text, data-oui-nul
  // lists attributes, style values and textarea text holding one. Put back what React would have
  // set; first in the list, so later behaviors measure the real text.
  behaviors.push({ sel: "oui-nul", init: function (el) {
    var p = el.parentNode;
    if (!p) return;
    p.replaceChild(document.createTextNode(String.fromCharCode(0)), el);
    p.normalize();
  } });
  behaviors.push({ sel: "[data-oui-nul]", init: function (el) {
    var d = JSON.parse(el.getAttribute("data-oui-nul")), k;
    for (k in d.a || {}) if (el.getAttribute(k) !== d.a[k]) el.setAttribute(k, d.a[k]);
    for (k in d.s || {}) if (el.style.getPropertyValue(k) !== d.s[k]) el.style.setProperty(k, d.s[k]);
    if (typeof d.t === "string" && el.textContent !== d.t) el.textContent = d.t;
  } });
  function runInit(w, el) {
    try { w.init(el); } catch (err) {
      var island = el.getAttribute && el.getAttribute("data-oui-island");
      if (island) el.__ouiIslandError = err && err.message ? err.message : String(err);
      reportError({ kind: island ? "island" : "behavior", message: err && err.message ? err.message : String(err), source: w.sel,
        component: island ? el.getAttribute(island === "widget" ? "data-oui-widget" : "data-oui-chart") : "",
        path: island ? el.getAttribute("data-oui-path") : "" });
    }
  }
  // Content of a portal (a Modal) waits in a hidden [data-oui-portal] node in #root until the
  // portal behavior moves it under <body> and scans it there: measured while hidden, it would
  // measure as zero.
  function inPortalSource(el) { var p = el.parentElement; return !!(p && p.closest("[data-oui-portal]")); }
  function scan(scope) {
    for (var i = 0; i < behaviors.length; i++) {
      var w = behaviors[i];
      var els = scope.querySelectorAll(w.sel);
      for (var j = 0; j < els.length; j++) if (!inPortalSource(els[j])) runInit(w, els[j]);
      if (scope.matches && scope.matches(w.sel) && !inPortalSource(scope)) runInit(w, scope);
    }
    if (document.querySelector("[data-oui-island]") || lastIslands) reportIslands();
  }
  // Standalone export (`render --standalone`, docs/adr/0011): no server behind the page.
  // Content upstream mounts on demand comes as <template data-oui-pane> after #root; behaviors
  // mount it with OUI.pane + OUI.morph. Every htmx request is cancelled (there is nothing to
  // send it to). One the user caused shows a notice instead of failing silently, unless the
  // control already did something on the page (typing, focus, blur, moving a slider, opening a
  // date picker's calendar).
  function isStandalone() { return !!(document.body && document.body.hasAttribute("data-oui-standalone")); }
  var noticeTimer = 0, noticeEl = null;
  var LOCAL_KINDS = { input: 1, focus: 1, blur: 1, local: 1, commit: 1, open: 1, ui: 1 };
  function notice() {
    var n = noticeEl;
    if (!n || !n.isConnected) {
      n = noticeEl = document.createElement("div");
      n.setAttribute("data-oui-standalone-notice", "");
      n.setAttribute("role", "status");
      n.style.cssText = "position:fixed;left:50%;bottom:16px;transform:translateX(-50%);z-index:2147483647;max-width:90vw;" +
        "padding:var(--openui-space-s) var(--openui-space-m);border-radius:var(--openui-radius-m);" +
        "background:var(--openui-inverted-background);color:var(--openui-background);font:var(--openui-text-body-sm);" +
        "box-shadow:var(--openui-shadow-m);pointer-events:none";
      n.textContent = "This is a saved copy of the page, so this control does nothing.";
      document.body.appendChild(n);
    }
    clearTimeout(noticeTimer);
    noticeTimer = setTimeout(function () { n.remove(); }, 4000);
  }
  document.addEventListener("htmx:beforeRequest", function (e) {
    if (!isStandalone()) return;
    e.preventDefault();
    var ev = e.detail.requestConfig && e.detail.requestConfig.triggeringEvent;
    if (ev && ev.type && LOCAL_KINDS[ev.type.replace(/^oui-/, "")]) return;
    var ua = navigator.userActivation;
    if (!ua || ua.isActive) notice();
  });
  // Live pages keep the templates of the last render in <head> (no layout, not in #root);
  // standalone pages have them after #root.
  function absorbPanes(box) {
    var old = document.querySelectorAll("head > template[data-oui-pane]");
    for (var i = 0; i < old.length; i++) old[i].remove();
    var ts = box.querySelectorAll(":scope > template[data-oui-pane]");
    for (var j = 0; j < ts.length; j++) document.head.appendChild(ts[j]);
    box.remove();
  }
  // The box a live render ends with (session.go): a hidden div holding only pane templates.
  // Matched by shape, not by its id, which a document's field could also use.
  function isPaneBox(node) {
    if (!node || node.nodeType !== 1 || node.tagName !== "DIV" || node.id !== "oui-panes" || !node.hidden) return false;
    for (var c = node.firstElementChild; c; c = c.nextElementSibling) if (!c.matches("template[data-oui-pane]")) return false;
    return true;
  }
  document.addEventListener("DOMContentLoaded", function () {
    var r = root(), box = r && r.lastElementChild;
    if (isPaneBox(box)) absorbPanes(box);
  });
  function pane(key) {
    if (!key) return null;
    var t = null, ts = document.querySelectorAll("head > template[data-oui-pane], body > template[data-oui-pane]");
    for (var i = 0; i < ts.length; i++) if (ts[i].getAttribute("data-oui-pane") === key) { t = ts[i]; break; }
    return t ? document.importNode(t.content, true) : null;
  }
  // Morph el into newEl, as a server render would, then run behavior inits on the result. newEl
  // is the same mount shown another way (a pane or table page from its template), so instance
  // marks never make it replace a node.
  var localMorph = false;
  function morphLocal(el, newEl) {
    var parent = el.parentNode, next = el.nextSibling;
    if (window.Idiomorph) {
      localMorph = true;
      try { window.Idiomorph.morph(el, newEl, { morphStyle: "outerHTML" }); } finally { localMorph = false; }
    } else el.replaceWith(newEl);
    var now = el.isConnected ? el : (next ? next.previousSibling : parent && parent.lastChild);
    if (now && now.nodeType === 1) {
      if (window.htmx) window.htmx.process(now);
      scan(now);
    }
    return now;
  }

  window.OUI = {
    standalone: isStandalone,
    // Standalone pages: a document fragment with the content of pane key, or null.
    pane: pane,
    morph: morphLocal,
    behavior: function (sel, init) { behaviors.push({ sel: sel, init: init }); if (document.readyState !== "loading" && !lateLoading) scan(document); },
    // Send an event for a handler id, e.g. from a behavior or a widget: OUI.send(el, "change", value, data).
    // A value "j:<JSON>" is sent as JSON, any other string as text.
    send: function (el, kind, value, data) {
      initShown();
      var d = { ouiData: data, ouiGen: shownGen };
      if (typeof value === "string" && value.slice(0, 2) === "j:") d.ouiJSON = value.slice(2); else d.ouiValue = value;
      el.dispatchEvent(new CustomEvent("oui-" + kind, { bubbles: false, detail: d }));
    },
    version: function () { return shown; },
    // Report a client-side problem to the session (shown by `htmx-oui status`).
    reportError: reportError,
    // Run behavior inits on a subtree outside #root (e.g. a portal moved to document.body).
    scan: function (scope) { scan(scope); },
  };
  // Scripts for islands the page had none of when it loaded (charts.js, the widget scripts)
  // are named, in load order, in <body data-oui-late>, which the server writes (ADR 0010).
  // When a render brings the first such island (a file edit added a chart or a widget), add
  // them. Behaviors that register meanwhile are scanned once, after the last script, so a
  // widget script is there before its islands mount.
  var late = null, lateLoading = 0;
  function needScripts() {
    var r = root();
    if (!r) return;
    if (!late) {
      try { late = JSON.parse(document.body.getAttribute("data-oui-late") || "{}") || {}; } catch (e) { late = {}; }
    }
    ["chart", "widget"].forEach(function (kind) {
      var list = late[kind];
      if (!Array.isArray(list) || !r.querySelector('[data-oui-island="' + kind + '"]')) return;
      delete late[kind];
      list.forEach(function (src) {
        var el = document.createElement("script");
        el.src = String(src);
        el.async = false;
        lateLoading++;
        el.onload = el.onerror = function (e) {
          if (e.type === "error") reportError({ kind: "error", message: "script " + src + " did not load" });
          if (!--lateLoading) scan(document);
        };
        document.head.appendChild(el);
      });
    });
  }
  document.addEventListener("DOMContentLoaded", function () { scan(document); needScripts(); });
  // An SSE push is scanned when its message is handled; its swap settles later without an xhr.
  document.addEventListener("htmx:afterSettle", function (e) {
    if (e.detail.xhr) { scan(e.detail.elt || document); needScripts(); }
  });
  document.addEventListener("htmx:sseMessage", function () {
    if (pushing) {
      var p = pushing, fs = fieldState(); pushing = null;
      trace("push", { ver: p.ver, gen: p.gen, applied: !!p.ver, vals: fs.vals, pend: fs.pend });
    }
    scan(document); needScripts();
  });
})();
// Upstream forms never navigate: React handles submit. Enter in a field must not reload the page.
document.addEventListener("submit", function (e) {
  if (e.target.closest && e.target.closest("#root")) e.preventDefault();
}, true);

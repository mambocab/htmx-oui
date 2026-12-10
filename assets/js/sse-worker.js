// One SSE stream for every tab of this browser on the daemon (docs/adr/0008, "One stream per
// browser"): a SharedWorker opens GET /hub once and attaches each tab's view with the view's own
// credential; each view's pushes go only to the tab that attached it. oui.js falls back to an
// EventSource per tab where SharedWorker is missing.
//
// Tab -> worker: {op: "open", key, s, t} and {op: "close", key}.
// Worker -> tab: {key, type: "open" | "error" | "event", event, data, id}.
"use strict";

var tabs = {}; // key -> {port, s, t, attached, attaching, held: events kept while attaching}
var hub = null; // {id, secret} of the current stream
var es = null;

function post(tab, m) {
  m.key = tab.key;
  try { tab.port.postMessage(m); } catch (e) {}
}

function connect() {
  es = new EventSource("/hub");
  es.addEventListener("hub", function (e) {
    try { hub = JSON.parse(e.data); } catch (x) { return; }
    for (var k in tabs) attach(tabs[k]);
  });
  es.addEventListener("v", function (e) {
    var m;
    try { m = JSON.parse(e.data); } catch (x) { return; }
    for (var k in tabs) {
      var t = tabs[k];
      if (t.s !== m.s) continue;
      // The view's first event (its current render) can arrive before the answer to its
      // attach request: keep the events until then, so the tab gets them after "open".
      if (t.attaching) { t.held.push(m); continue; }
      if (t.attached) deliver(t, m);
    }
  });
  es.onerror = function () {
    // The stream broke (daemon restart): a new hub follows; every view attaches again.
    hub = null;
    for (var k in tabs) if (tabs[k].attached) { tabs[k].attached = false; post(tabs[k], { type: "error" }); }
    if (es.readyState === EventSource.CLOSED) { es = null; setTimeout(function () { if (!es && Object.keys(tabs).length) connect(); }, 3000); }
  };
}

function deliver(t, m) {
  post(t, { type: "event", event: m.e, data: m.d, id: m.id || "" });
  if (m.e === "gone") {
    // The view closed; as a page's own stream would, try again in 10 s (and hear "gone").
    t.attached = false;
    setTimeout(attach.bind(null, t), 10000);
  }
}

function request(path, tab) {
  return fetch(path, { method: "POST", headers: {
    "X-Oui-Session": tab.s, "X-Oui-Token": tab.t, "X-Oui-Hub": hub.id, "X-Oui-Hub-Secret": hub.secret,
  } });
}

function attach(tab) {
  if (!tabs[tab.key] || !hub || tab.attached || tab.attaching) return;
  tab.attaching = true;
  tab.held = [];
  var h = hub;
  request("/hub/attach", tab).then(function (r) {
    var held = tab.held;
    tab.attaching = false;
    tab.held = [];
    if (!tabs[tab.key] || hub !== h) {
      // The tab closed or the stream changed while the request was out. A tab still open
      // attaches to the current hub (its "hub" event skipped the tab, which was attaching). A
      // closed tab's view, attached to a hub that still runs, is detached: it would otherwise
      // count as connected for as long as the browser keeps the worker.
      if (tabs[tab.key]) attach(tab);
      else if (r.status === 204 && hub === h) detach(tab);
      return;
    }
    if (r.status === 204) {
      tab.attached = true;
      post(tab, { type: "open" });
      for (var i = 0; i < held.length && tab.attached; i++) deliver(tab, held[i]);
    } else if (r.status === 410) {
      // The view is gone: the page reloads for a new one (oui.js limits that to once in 10 s).
      // A page's own stream opens and then says "gone"; so does this.
      post(tab, { type: "open" });
      post(tab, { type: "event", event: "gone", data: "", id: "" });
      setTimeout(function () { if (tabs[tab.key]) attach(tab); }, 10000);
    } else {
      post(tab, { type: "error" });
      setTimeout(function () { if (tabs[tab.key]) attach(tab); }, 3000);
    }
  }, function () {
    tab.attaching = false;
    tab.held = [];
    post(tab, { type: "error" });
    setTimeout(function () { if (tabs[tab.key]) attach(tab); }, 3000);
  });
}

// detach ends the closed tab's attachment, unless another open tab shows the same view.
function detach(tab) {
  for (var k in tabs) if (tabs[k].s === tab.s) return;
  request("/hub/detach", tab).catch(function () {});
}

function close(key) {
  var tab = tabs[key];
  if (!tab) return;
  delete tabs[key];
  if (tab.attached && hub) detach(tab);
}

self.onconnect = function (e) {
  var port = e.ports[0];
  var keys = [];
  port.onmessage = function (m) {
    var d = m.data || {};
    if (d.op === "open" && d.key && d.s) {
      tabs[d.key] = { key: d.key, port: port, s: d.s, t: d.t, attached: false };
      keys.push(d.key);
      if (!es) connect(); else attach(tabs[d.key]);
    } else if (d.op === "close" && d.key) {
      close(d.key);
    }
  };
  // Chromium tells a port's other end it closed (the tab went away without a "close").
  port.addEventListener("close", function () { keys.forEach(close); });
  port.start();
};

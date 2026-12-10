// Keeps the browser tests off the network. offline(browser) makes every context the browser
// opens (browser.newContext, browser.newPage) fail each request to a host other than 127.0.0.1
// or localhost at once, with net::ERR_INTERNET_DISCONNECTED, on the upstream side and ours
// alike. A page that loads an outside resource (a citation favicon from www.google.com, an image
// URL in a program) then renders the same failure whether the machine is online, offline or
// behind a slow proxy. A test that wants an outside resource routes it itself: a route added
// later takes precedence (interact/content.mjs serves favicons this way).
//
// OUI_SHOW_BLOCKED=1 prints each blocked URL once on stderr.
//
// networkIdle(page) stands in for page.waitForLoadState("networkidle"), which never resolves on
// our pages: the request for the page's SharedWorker script (assets/js/sse-worker.js, one SSE
// stream per browser, ADR 0008) starts in the page but finishes in the worker, where Playwright
// does not see it, so Playwright counts it as in flight for good. offline() counts every page's
// requests from its creation; networkIdle waits until none but that one and event streams (a
// page's own stream where there is no SharedWorker) has been in flight for 500 ms.
const local = /^(https?|wss?):\/\/(127\.0\.0\.1|localhost|\[::1\])(:\d+)?(\/|$)/;
export const isOutside = (url) => /^(https?|wss?):/.test(url) && !local.test(url);

const shown = new Set();
export async function blockOutside(ctx) {
  await ctx.route((u) => isOutside(u.href), (route) => {
    const url = route.request().url();
    if (process.env.OUI_SHOW_BLOCKED && !shown.has(url)) { shown.add(url); process.stderr.write(`blocked outside request: ${url}\n`); }
    return route.abort("internetdisconnected");
  });
}

export function offline(browser) {
  const newContext = browser.newContext.bind(browser), newPage = browser.newPage.bind(browser);
  browser.newContext = async (...a) => { const ctx = await newContext(...a); await blockOutside(ctx); ctx.on("page", track); return ctx; };
  browser.newPage = async (...a) => { const page = await newPage(...a); await blockOutside(page.context()); track(page); return page; };
  return browser;
}

const workerScript = /\/assets\/js\/sse-worker\.js(\?|$)/;
const flights = new WeakMap(); // page -> {n, last}
function track(page) {
  if (flights.has(page)) return flights.get(page);
  const f = { n: 0, last: Date.now() }, live = new Set();
  flights.set(page, f);
  page.on("request", (r) => { if (!workerScript.test(r.url()) && r.resourceType() !== "eventsource") { live.add(r); f.n = live.size; f.last = Date.now(); } });
  const done = (r) => { if (live.delete(r)) { f.n = live.size; f.last = Date.now(); } };
  page.on("requestfinished", done);
  page.on("requestfailed", done);
  return f;
}

/** Waits until the page has had no request in flight (but its SSE worker's script) for 500 ms. */
export async function networkIdle(page, { timeout = 30000 } = {}) {
  const f = track(page), end = Date.now() + timeout;
  for (;;) {
    const quiet = f.n === 0 ? Date.now() - f.last : 0;
    if (quiet >= 500) return;
    if (Date.now() > end) throw new Error(`networkIdle: ${f.n} request(s) still in flight after ${timeout} ms`);
    await page.waitForTimeout(Math.min(100, 500 - quiet || 100));
  }
}

/**
 * Waits until the page is still: frames (default 5) animation frames in a row with no DOM
 * change, no scroll event and no finite CSS animation or transition running (endless ones,
 * spinners, are left). For what a step sets off that a fixed wait can miss on a slow machine: a
 * smooth scroll that a carousel's buttons follow, a transition, a state update in a later
 * frame. Throws after timeout ms (default 10000) of motion, naming what still moved.
 */
export async function quiet(page, { frames = 5, timeout = 10000 } = {}) {
  const why = await page.evaluate(([frames, timeout]) => new Promise((resolve) => {
    let still = 0, moved = "", end = performance.now() + timeout;
    const mo = new MutationObserver(() => { moved = "the DOM changed"; });
    mo.observe(document, { subtree: true, childList: true, attributes: true, characterData: true });
    const onScroll = () => { moved = "a scroll"; };
    document.addEventListener("scroll", onScroll, true);
    const finish = (r) => { mo.disconnect(); document.removeEventListener("scroll", onScroll, true); resolve(r); };
    const tick = () => {
      if (!moved && document.getAnimations().some((a) => a.playState === "running" && Number.isFinite(a.effect?.getComputedTiming().endTime))) moved = "an animation";
      if (moved) { still = 0; if (performance.now() > end) return finish(moved); moved = ""; } else if (++still >= frames) return finish("");
      requestAnimationFrame(tick);
    };
    requestAnimationFrame(tick);
  }), [frames, timeout]);
  if (why) throw new Error(`quiet: ${why} still after ${timeout} ms`);
}

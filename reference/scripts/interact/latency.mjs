// --latency MS for the interaction suites: every POST from our page to the daemon waits MS
// before it is sent, as on a slow link. A person's keys and clicks keep their own pace, so steps
// that type fast run ahead of the server's answers. busy() reports a POST still on its way; the
// suites wait for it before they compare (harness.mjs settleOurs).
const local = /^https?:\/\/(127\.0\.0\.1|localhost)(:\d+)?\//;

export async function addLatency(page, ms) {
  let inflight = 0;
  if (ms > 0) {
    await page.route((u) => local.test(u.href), async (route) => {
      if (route.request().method() !== "POST") return route.fallback();
      inflight++;
      try {
        await new Promise((r) => setTimeout(r, ms));
        await route.fallback();
      } finally {
        inflight--;
      }
    });
  }
  return { busy: () => inflight > 0 };
}

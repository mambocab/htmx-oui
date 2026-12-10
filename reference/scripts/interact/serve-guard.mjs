// Guards for the interaction harnesses' daemon: fail loudly instead of silently testing a
// stale server (a leftover htmx-oui on the port answers the browser while ours failed to bind).
import net from "node:net";

/** Exits (code 2) if something already listens on 127.0.0.1:port. */
export async function assertPortFree(port) {
  const inUse = await new Promise((resolve) => {
    const s = net.connect(port, "127.0.0.1");
    s.once("connect", () => { s.destroy(); resolve(true); });
    s.once("error", () => resolve(false));
  });
  if (inUse) {
    console.error(`FAIL: port ${port} is already in use (a leftover htmx-oui server?). Kill it or pass --port.`);
    process.exit(2);
  }
}

/**
 * Exits (code 2) if the spawned daemon exits before stop() is called. The daemon is killed
 * when this process ends any way (a crash, an exit, SIGTERM or SIGINT), so a harness that
 * dies early leaves no daemon holding its port for the next run.
 */
export function guardServer(proc) {
  let stopping = false;
  const kill = () => { if (proc.exitCode === null && proc.signalCode === null) proc.kill(); };
  proc.once("exit", (code, signal) => {
    if (stopping) return;
    console.error(`FAIL: htmx-oui serve exited during the run (${signal || "code " + code})`);
    process.exit(2);
  });
  const onSignal = (sig) => { kill(); process.exit(sig === "SIGINT" ? 130 : 143); };
  process.on("exit", kill);
  process.on("SIGTERM", onSignal);
  process.on("SIGINT", onSignal);
  return {
    stop() {
      stopping = true;
      kill();
      process.off("exit", kill);
      process.off("SIGTERM", onSignal);
      process.off("SIGINT", onSignal);
    },
  };
}

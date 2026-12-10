# 0008: Security model

Status: Accepted

## Threat model

Protect against web pages in the human's browser (cross-site requests, DNS rebinding),
against documents (agent-written files) running code, and, when the daemon listens beyond
loopback, against other machines that reach its port. Not protected: other processes of the
same OS user. They can read `<dir>/.htmx-oui/daemon.json` (token included) and the files
themselves anyway; `.htmx-oui` is mode 0700 and its files 0600 so other users can't.

## Decision

- Bind to 127.0.0.1 by default. Reject requests whose Host isn't the bound address (DNS
  rebinding) and state-changing requests whose Origin doesn't match. A loopback or
  all-interfaces address (`0.0.0.0`, `[::]`) also accepts `localhost`, `127.0.0.1` and `[::1]`
  with its port. When the person's browser reaches the daemon by another name (a forwarded
  port, a container's or another machine's hostname), `serve --allow-host HOST[:PORT]`
  (repeatable) adds that name; `HOST` alone means our port, `HOST:PORT` is taken as given. The
  credentials below still apply to every allowed name; nothing else is accepted.
- On a non-loopback address (`--addr 0.0.0.0:PORT`, `[::]:PORT` or a machine's own address),
  a request whose TCP peer is not loopback is served only under a name given with
  `--allow-host`: pages, their credentials, `/ev`, `/client-error`, `/sse`, the hub and the
  assets all answer 421 otherwise. The Host header is the client's to choose, so a loopback
  name proves nothing from another machine: before this rule, `Host: 127.0.0.1:PORT` from a
  network peer got a page and its credential and could answer as the person. A browser on
  this machine, directly or through a port forward (`ssh -L`, an editor's forwarding),
  connects from loopback and keeps the loopback names. A port published from a container
  (`docker run -p`) arrives from the bridge's gateway, not loopback, so the agent in the
  container passes the name in the person's URL (`--allow-host localhost:PORT`); publish it
  on the host's loopback (`-p 127.0.0.1:PORT:PORT`) so that name is not offered to the
  network. A browser on this machine that uses the machine's network address counts as
  another machine too. Anyone who reaches the port under an `--allow-host` name gets the
  pages and can answer them: name only hosts the person's network keeps to them. `/api/`
  keeps its own rule, the run token, from any peer. `serve` says at start, when it listens
  beyond loopback, which names other machines are served under. Rejected: a secret in the
  page URL, which would close the port to everyone without the URL but changes every link
  the agent hands out.
- A per-run token guards every `/api/` request (the agent API exposes what the human typed
  and writes files). It is only in `daemon.json`, never in a page.
- Each page view (session) has its own random credential, written only into that view's page.
  `/ev` and `/client-error` need it (`X-Oui-Token`, checked against the session the request
  names); the SSE stream needs it in its URL (`/sse?s=ID&t=CRED`)
  because the pushes carry what the page shows. The run token is refused there, and a page
  credential is refused on `/api/`.
- One stream per browser. A browser allows 6 HTTP/1.1 connections per host, and a stream per
  tab held them all: with 6 tabs open a 7th never loaded and the open tabs' clicks queued
  forever. Pages therefore share one stream through a SharedWorker
  (`assets/js/sse-worker.js`; oui.js gives the htmx SSE extension a stand-in for its
  EventSource). The worker opens `GET /hub`; the stream's first event names the hub and a
  random secret, which only the stream's reader sees. For each tab the worker posts
  `/hub/attach` with the hub id and secret (`X-Oui-Hub`, `X-Oui-Hub-Secret`) and that tab's own
  view id and credential (`X-Oui-Session`, `X-Oui-Token`), which the guard checks as for
  `/ev`, Origin included. The credential rules are unchanged: a view's pushes reach a hub only
  after its credential was shown, the worker passes them only to the tab that attached that
  view (the tab whose page carried the credential), and an attachment counts as the view's
  SSE connection (it arms exec tools and keeps the view from eviction). `/hub/detach` ends one
  when its tab goes (pagehide, or the port closing), also when the tab went while its attach
  was out; the stream ending ends them all, and a tab whose attach was out when the stream
  changed attaches to the new hub. A view
  the daemon no longer has answers 410, and the page reloads as on `/sse`'s "gone". At most 64
  hubs, 256 views each; a cross-site `GET /hub` is refused. Where SharedWorker is missing
  (Chrome on Android) each page keeps its own `/sse` stream, with the old limit.
  Rejected: BroadcastChannel leader election (one tab holds the stream and relays to the
  others) would hand every view's pushes to every tab of the origin, against the rule above,
  and the stream would move whenever the leader tab closed; HTTP/2 lifts the limit only over
  TLS, which a localhost daemon doesn't have.
- A load of `/p/NAME` that another site caused (`Sec-Fetch-Site: cross-site`) is refused
  unless it is a top-level navigation, so a person can still follow a link to the page from a
  web chat, but another site can't open views in images, frames or fetches. Each page keeps
  at most 16 views; a new one evicts the least recently seen view with no browser connected.
  A view with no browser connected defers renders until one connects.
- A click (any action-triggering event) that carries no generation is dropped, like one from
  an older generation (ADR 0002).
- CSP: `script-src 'self'`; scripts are only bundled assets and the `--widgets` dirs named at
  startup (which ones a page loads, and in what order, is decided by those dirs alone: ADR
  0010).
  Documents can never add a script: every document string is escaped, and the language has no
  raw-HTML escape hatch. `style-src 'self' 'unsafe-inline'` because upstream components and the
  Prism themes use inline styles.
- `img-src *` as upstream: images are arbitrary URLs. Consequence: a document can put state
  (e.g. form values) into an image URL and leak it to a remote host without a click. Upstream
  has the same property; agents write the documents, so this is accepted.
- Exec tools are off unless `--allow-exec-tools`. A session runs them only after its page
  proved it read the page: its SSE connection opened, or an event carrying its credential
  arrived.
  A bare GET of `/p/NAME` from another site therefore can't run them (static JSON tools aren't
  gated). Each run has a 30 s timeout, 2 s more for children holding stdout open, and a
  16 MiB output limit.
- `/vendor/` serves only the bundled libraries and the libraries the widgets dirs'
  `vendor.json` files list; `/widgets/` serves only their widget scripts. No other file in a
  widgets dir is served.
- A `.oui` file that is a symbolic link is read only if it resolves inside the served dir; one
  that points outside (absolute or `../`) reads as no file: no page, no `patch` through it, a
  line in the daemon log. Links within the dir work.
- Request bodies of `patch` and `stream` are limited to 8 MiB.
- `@OpenUrl` opens a URL only if upstream's `safeUrl` accepts it: not empty, and after control
  characters are removed, not a `javascript:`, `data:`, `vbscript:` or `file:` URL. Every
  `@OpenUrl` step of an action opens, in order, as upstream's chat does.
- Pages report their own script errors and island status with `POST /client-error`, guarded like
  `/ev` (the session's credential, Origin), at most 32 KiB per report and 30 reports a minute
  per session; the session keeps 20 distinct errors and the latest island list. The browser may
  only set UI-state keys the current render issued.
- `POST /trace` exists only on a daemon started with `HTMX_OUI_TRACE` (ADR 0009). It needs
  the session's credential, reads at most 64 KiB, and only appends to the trace file.

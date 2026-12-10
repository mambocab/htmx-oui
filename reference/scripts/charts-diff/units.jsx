// Hook / reconciliation / event semantics cases for the differential harness.
// Each case drives a tiny component tree through `ctx` and records what ran
// (renders, effects, cleanups, refs, handlers, DOM seen) in `ctx.log`. The same
// file is bundled against real React and against runtime.js; the traces must match.
import {
  createContext,
  forwardRef,
  memo,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "../../../assets/js/charts-src/lib/react.js";
import { createPortal, flushSync } from "../../../assets/js/charts-src/lib/react-dom.js";

// Components log through this (set per case).
let L = () => {};
const html = (el) => (el ? el.innerHTML.replace(/ data-oui-island="chart"/g, "") : null);

function Effects({ name, dep, children }) {
  L(`render ${name}`);
  useLayoutEffect(() => {
    L(`layout ${name} ${dep}`);
    return () => L(`layout-cleanup ${name} ${dep}`);
  }, [dep]);
  useEffect(() => {
    L(`passive ${name} ${dep}`);
    return () => L(`passive-cleanup ${name} ${dep}`);
  }, [dep]);
  const ref = useCallback((n) => L(`ref ${name} ${n ? n.tagName : null}`), [name]);
  return (
    <div ref={ref} data-name={name}>
      {children}
    </div>
  );
}

const ctxA = createContext("default");
const Consumer = memo(function Consumer({ tag }) {
  const v = useContext(ctxA);
  L(`consumer ${tag} ${v}`);
  return <span>{v}</span>;
});

let store = { v: 0, ls: new Set() };
const sub = (f) => {
  store.ls.add(f);
  return () => store.ls.delete(f);
};
const setStore = (v) => {
  store.v = v;
  store.ls.forEach((f) => f());
};

export const units = {
  // Mount, update with deps change, unmount: render / layout / passive / ref order.
  async effectOrder(ctx) {
    L = ctx.L;
    const tree = (d1, d2, show = true) => (
      <Effects name="P" dep={d1}>
        <Effects name="A" dep={d1} />
        {show ? <Effects name="B" dep={d2} /> : null}
      </Effects>
    );
    ctx.render(tree(1, 1), true);
    L("-- after sync mount");
    await ctx.task();
    ctx.render(tree(2, 1), true);
    L("-- after sync update");
    await ctx.task();
    ctx.render(tree(2, 1, false), true);
    L("-- after sync remove B");
    await ctx.task();
    ctx.unmount();
    L("-- after unmount");
    await ctx.task();
  },

  // Async (default-lane) renders: when do passive effects run relative to the render call?
  async asyncTiming(ctx) {
    L = ctx.L;
    ctx.render(<Effects name="X" dep={1} />, false);
    L("-- render returned");
    await Promise.resolve();
    L("-- microtask");
    await ctx.task();
    L("-- task");
    await ctx.frames();
    L("-- frames");
    ctx.render(<Effects name="X" dep={2} />, false);
    await ctx.frames();
    ctx.unmount();
    await ctx.task();
  },

  // setState inside layout vs passive effects.
  async effectSetState(ctx) {
    L = ctx.L;
    function C() {
      const [a, setA] = useState(0);
      const [b, setB] = useState(0);
      L(`render a=${a} b=${b}`);
      useLayoutEffect(() => {
        if (a === 0) setA(1);
        L(`layout a=${a} dom=${html(ctx.container)}`);
      }, [a]);
      useEffect(() => {
        if (b === 0) setB(1);
        L(`passive b=${b} dom=${html(ctx.container)}`);
      }, [b]);
      return (
        <i>
          {a}
          {b}
        </i>
      );
    }
    ctx.render(<C />, true);
    L(`-- after sync mount dom=${html(ctx.container)}`);
    await ctx.task();
    L(`-- task dom=${html(ctx.container)}`);
    await ctx.frames();
    L(`-- frames dom=${html(ctx.container)}`);
  },

  // Batching in a discrete handler, in a timeout, in a native listener, in a microtask.
  async batching(ctx) {
    L = ctx.L;
    let setters;
    function C() {
      const [a, setA] = useState(0);
      const [b, setB] = useState(0);
      setters = { setA, setB };
      L(`render ${a} ${b}`);
      useLayoutEffect(() => {
        L(`layout ${a} ${b}`);
      });
      return (
        <button
          id="u-btn"
          onClick={() => {
            setA((x) => x + 1);
            L(`click after setA dom=${html(ctx.container)}`);
            setB((x) => x + 1);
          }}
        >
          {a}:{b}
        </button>
      );
    }
    ctx.render(<C />, true);
    await ctx.task();
    await ctx.click("#u-btn");
    L(`-- after click dom=${html(ctx.container)}`);
    setTimeout(() => {
      setters.setA((x) => x + 10);
      setters.setB((x) => x + 10);
      L(`timeout after sets dom=${html(ctx.container)}`);
    }, 0);
    await ctx.frames();
    L(`-- after timeout dom=${html(ctx.container)}`);
    ctx.container.querySelector("#u-btn").addEventListener("mousedown", () => {
      setters.setA((x) => x + 100);
      L(`native after set dom=${html(ctx.container)}`);
    });
    await ctx.click("#u-btn");
    L(`-- after native+click dom=${html(ctx.container)}`);
    await ctx.frames();
    L(`-- frames dom=${html(ctx.container)}`);
    flushSync(() => setters.setB(7));
    L(`-- after flushSync dom=${html(ctx.container)}`);
    Promise.resolve().then(() => setters.setB(8));
    await ctx.frames();
    L(`-- after microtask set dom=${html(ctx.container)}`);
  },

  // Bail-outs: same-value setState, memo with and without custom compare, context through memo.
  async bailouts(ctx) {
    L = ctx.L;
    let set;
    const Child = memo(function Child({ v }) {
      L(`child ${v}`);
      return <b>{v}</b>;
    });
    const Child2 = memo(
      function Child2({ v }) {
        L(`child2 ${v.n}`);
        return <b>{v.n}</b>;
      },
      (a, b) => a.v.n === b.v.n,
    );
    function P() {
      const [s, setS] = useState(0);
      set = setS;
      L(`parent ${s}`);
      return (
        <ctxA.Provider value={s > 1 ? "two" : "low"}>
          <Child v={1} />
          <Child2 v={{ n: Math.min(s, 1) }} />
          <Consumer tag="c" />
        </ctxA.Provider>
      );
    }
    ctx.render(<P />, true);
    await ctx.task();
    flushSync(() => set(0));
    L("-- same value");
    flushSync(() => set(1));
    L("-- 1");
    flushSync(() => set(2));
    L("-- 2");
    flushSync(() => set(2));
    L("-- 2 again");
    flushSync(() => set(3));
    L("-- 3");
  },

  // Refs: callback refs with cleanup (React 19), changing refs, object refs, forwardRef.
  async refs(ctx) {
    L = ctx.L;
    const obj = { current: null };
    const F = forwardRef(function F(props, ref) {
      return <em ref={ref}>{props.t}</em>;
    });
    function C({ mode }) {
      const r1 = useCallback(
        (n) => {
          L(`r1 ${n && n.tagName}`);
          if (mode === "cleanup") return () => L("r1 cleanup");
        },
        [mode],
      );
      useLayoutEffect(() => {
        L(`layout obj=${obj.current && obj.current.tagName}`);
        return () => L(`layout-cleanup obj=${obj.current && obj.current.tagName}`);
      });
      return (
        <div>
          <span ref={r1} />
          {mode !== "none" ? <F ref={obj} t={mode} /> : null}
          <i
            ref={(n) => {
              L(`inline ${n && n.tagName}`);
            }}
          />
        </div>
      );
    }
    ctx.render(<C mode="a" />, true);
    L("-- mount");
    ctx.render(<C mode="cleanup" />, true);
    L("-- cleanup mode");
    ctx.render(<C mode="b" />, true);
    L("-- b");
    ctx.render(<C mode="none" />, true);
    L(`-- none obj=${obj.current}`);
    ctx.unmount();
    L("-- unmount");
  },

  // Keyed reconciliation: node identity across reorders, insertions, removals, type changes.
  async keys(ctx) {
    L = ctx.L;
    const ids = () =>
      [...ctx.container.querySelectorAll("li, p")]
        .map((n) => (n.__id ??= "n" + ctx.seq++) + ":" + n.tagName + ":" + n.textContent)
        .join(",");
    function Item({ k }) {
      useEffect(() => {
        L(`mount ${k}`);
        return () => L(`unmount ${k}`);
      }, [k]);
      return <li>{k}</li>;
    }
    const list = (ks, extra) => (
      <ul>
        {extra}
        {ks.map((k) => (
          <Item key={k} k={k} />
        ))}
        <li>tail</li>
      </ul>
    );
    for (const [ks, extra] of [
      [["a", "b", "c"]],
      [["c", "a", "b"]],
      [["c", "b"]],
      [["d", "c", "b", "e"]],
      [["d", "c", "b", "e"], <p key="x">x</p>],
      [["d", "c", "b", "e"], <p>y</p>],
      [["e", "d"], [<p key="p1">1</p>, <p key="p2">2</p>]],
      [["e", "d"], [<p key="p2">2</p>, <p key="p1">1</p>]],
      [["e", "d"], [<li key="p2">2</li>, <p key="p1">1</p>]],
    ]) {
      // Which nodes get (re)inserted, not just the final order: React moves only the
      // children that fell behind the last kept one.
      const mo = new MutationObserver(() => {});
      mo.observe(ctx.container, { childList: true, subtree: true });
      ctx.render(list(ks, extra), true);
      const moved = mo.takeRecords().flatMap((r) => [...r.addedNodes].map((n) => "+" + n.textContent));
      mo.disconnect();
      await ctx.task();
      L(ids() + " inserted " + moved.join(" "));
    }
    // Fragments and nested arrays at the same position.
    ctx.render(
      <div>
        <>
          <p>f1</p>
          <p>f2</p>
        </>
        {[<p key="z">z</p>]}
      </div>,
      true,
    );
    L(ids());
    ctx.render(
      <div>
        <p>f1</p>
        <p>f2</p>
        {[<p key="z">z</p>]}
      </div>,
      true,
    );
    L(ids());
    ctx.render(
      <div>
        {[<p key="z">z</p>]}
        <>
          <p>f1</p>
          <p>f2</p>
        </>
      </div>,
      true,
    );
    L(ids());
  },

  // Context: nested providers, provider value change reaching consumers through memo, default.
  async context(ctx) {
    L = ctx.L;
    const Mid = memo(function Mid() {
      L("mid");
      return (
        <>
          <Consumer tag="inner" />
          <ctxA.Provider value="nested">
            <Consumer tag="nested" />
          </ctxA.Provider>
        </>
      );
    });
    const r = (v) => (
      <div>
        <Consumer tag="outside" />
        <ctxA.Provider value={v}>
          <Mid />
        </ctxA.Provider>
      </div>
    );
    ctx.render(r("x"), true);
    L("--");
    ctx.render(r("y"), true);
    L("--");
    ctx.render(r("y"), true);
  },

  // Render-phase updates, useMemo/useCallback identity, useId, setState after unmount.
  async misc(ctx) {
    L = ctx.L;
    let late;
    function C({ n }) {
      const [prev, setPrev] = useState(n);
      const [derived, setDerived] = useState(0);
      if (prev !== n) {
        setPrev(n);
        setDerived((d) => d + 1);
      }
      const m = useMemo(() => ({ n }), [n]);
      const cb = useCallback(() => n, [n]);
      const r = useRef({ m: null, cb: null });
      L(`render n=${n} prev=${prev} derived=${derived} memoSame=${r.current.m === m} cbSame=${r.current.cb === cb}`);
      useLayoutEffect(() => {
        r.current = { m, cb };
      });
      const [, setX] = useState(0);
      late = setX;
      const id = useId();
      L(`id ${/^(_r_|«r|:r)[0-9a-z]+(_|»|:)$/.test(id)}`);
      return <p id={id}>{derived}</p>;
    }
    ctx.render(<C n={1} />, true);
    ctx.render(<C n={1} />, true);
    ctx.render(<C n={2} />, true);
    L(`dom ${html(ctx.container).replace(/id="[^"]*"/, "id")}`);
    ctx.unmount();
    late(5);
    await ctx.task();
    L("-- late set ok");
  },

  // useSyncExternalStore: change during commit, change between render and subscribe, selector change.
  async externalStore(ctx) {
    L = ctx.L;
    store = { v: 0, ls: new Set() };
    function C({ sel }) {
      const v = useSyncExternalStore(sub, () => sel(store.v));
      L(`render ${v}`);
      useLayoutEffect(() => {
        if (store.v === 0) setStore(1); // change before the passive subscribe
      }, []);
      return <s>{v}</s>;
    }
    const id = (x) => x;
    ctx.render(<C sel={id} />, true);
    L(`-- mount dom=${html(ctx.container)}`);
    await ctx.frames();
    L(`-- settled dom=${html(ctx.container)}`);
    setStore(2);
    L(`-- set 2 dom=${html(ctx.container)}`);
    await ctx.frames();
    L(`-- frames dom=${html(ctx.container)}`);
    ctx.render(<C sel={(x) => x * 10} />, true);
    L(`-- selector dom=${html(ctx.container)}`);
    ctx.unmount();
    setStore(3);
    L(`listeners ${store.ls.size}`);
  },

  // Events: enter/leave across children and into a portal, bubbling out of a portal,
  // stopPropagation, unknown on* props, onScroll not bubbling, focus/blur.
  async events(ctx) {
    L = ctx.L;
    // A portal container of its own: with document.body as a portal container, React
    // dispatches onMouseEnter twice when the pointer comes from <body> (its listener on
    // body handles the mouseout, its root listener the mouseover); runtime.js treats the
    // page around an island as part of the React tree, as it is upstream.
    const body = document.getElementById("u-portal-host") || document.body.appendChild(Object.assign(document.createElement("div"), { id: "u-portal-host" }));
    function C() {
      const [hot, setHot] = useState(false);
      return (
        <div
          id="u-outer"
          style={{ position: "absolute", left: 0, top: 0, width: 300, height: 200 }}
          onMouseEnter={(e) => L(`outer enter ${e.target.id} ${e.type}`)}
          onMouseLeave={(e) => L(`outer leave ${e.target.id}`)}
          onClick={(e) => L(`outer click ${e.target.id} cur=${e.currentTarget.id} native=${!!e.nativeEvent}`)}
          onMouseMove={() => {}}
          onContextMenu={() => {
            L(`outer contextmenu`);
          }}
          onPointerCancel={() => {
            L("pointercancel");
          }}
          onFocus={(e) => L(`outer focus ${e.target.id}`)}
          onBlur={(e) => L(`outer blur ${e.target.id}`)}
          onScroll={() => L("outer scroll (bubbled)")}
          onClickCapture={(e) => L(`outer click capture ${e.target.id}`)}
        >
          <div
            id="u-inner"
            style={{ width: 100, height: 100 }}
            onMouseEnter={() => {
              L("inner enter");
              setHot(true);
            }}
            onMouseLeave={() => {
              L("inner leave");
              setHot(false);
            }}
            onClick={(e) => {
              L(`inner click hot=${hot}`);
              if (hot === "stop") e.stopPropagation();
            }}
          >
            {hot ? "hot" : "cold"}
          </div>
          <div id="u-scroll" style={{ height: 40, overflow: "auto" }} onScroll={() => L("scroll")}>
            <div style={{ height: 400 }} />
          </div>
          <button id="u-focus">f</button>
          {createPortal(
            <div
              id="u-portal"
              style={{ position: "absolute", left: 400, top: 0, width: 100, height: 100 }}
              onMouseEnter={() => L("portal enter")}
              onMouseLeave={() => L("portal leave")}
            >
              portal
            </div>,
            body,
          )}
        </div>
      );
    }
    ctx.render(<C />, true);
    await ctx.task();
    await ctx.move(600, 500);
    await ctx.move(250, 150);
    L(`-- in outer`);
    await ctx.move(50, 50);
    L(`-- in inner dom=${ctx.container.querySelector("#u-inner").textContent}`);
    await ctx.click("#u-inner");
    await ctx.move(450, 50);
    L("-- in portal");
    await ctx.click("#u-portal");
    await ctx.move(250, 150);
    await ctx.move(600, 500);
    L("-- out");
    await ctx.contextmenu("#u-outer");
    ctx.container.querySelector("#u-scroll").scrollTop = 50;
    await ctx.frames();
    ctx.container.querySelector("#u-focus").focus();
    ctx.container.querySelector("#u-focus").blur();
    ctx.unmount();
    await ctx.task();
    L(`portal left ${!!document.getElementById("u-portal")}`);
  },

  // React DOM attribute/style rules for the prop shapes the charts and stand-ins use.
  async domProps(ctx) {
    L = ctx.L;
    const v = (k) => (
      <div>
        <div
          className={k ? "a b" : undefined}
          style={k ? { width: 10, opacity: 0.5, "--x": 3, zIndex: 2, flex: 1, lineHeight: 2, margin: "" } : undefined}
          aria-hidden={k ? true : false}
          data-flag={k ? false : true}
          hidden={k}
          tabIndex={k ? 0 : -1}
          title={k ? null : "t"}
          draggable={k}
          role={k ? "img" : undefined}
          id={k ? 5 : undefined}
          dangerouslySetInnerHTML={k === 2 ? { __html: "<b>x</b>" } : undefined}
        />
        <svg viewBox="0 0 10 10" preserveAspectRatio="none" xmlns="http://www.w3.org/2000/svg">
          <defs>
            <linearGradient id="g" gradientUnits="userSpaceOnUse" x1={0} y1={k ? 1 : 0}>
              <stop offset="0%" stopColor="red" stopOpacity={k ? 0.5 : 1} />
            </linearGradient>
            <clipPath id="c" clipPathUnits="userSpaceOnUse">
              <rect rx={2} />
            </clipPath>
          </defs>
          <text textAnchor="middle" dominantBaseline="central" fontSize={12} fill={k ? "red" : undefined}>
            {k ? 1 : 0}
            {"x"}
          </text>
          <path d="M0 0" strokeWidth={2} strokeLinecap="round" vectorEffect="non-scaling-stroke" clipPath="url(#c)" />
          <foreignObject width={10} height={10}>
            <div style={{ width: 1 }}>in</div>
          </foreignObject>
        </svg>
      </div>
    );
    for (const k of [false, true, 2, false]) {
      ctx.render(v(k), true);
      L(html(ctx.container));
      L(
        [...ctx.container.querySelectorAll("*")]
          .map((n) => n.namespaceURI.split("/").pop())
          .join(","),
      );
    }
  },
};

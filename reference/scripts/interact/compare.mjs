// DOM comparison shared by fidelity.mjs and the interaction suites. normalize runs in the page
// (pass it to page.evaluate): it returns #root, the portals under <body> and the focused
// element as text, with sorted attributes and styles, canonical ids, no htmx-oui behavior
// attributes or htmx-* classes, and without upstream ThemeProvider's per-instance
// openui-theme-portal-* class on portals (README "Known deviations"), then ("== styles") the
// computed style of every element it listed (and of its ::before and ::after when they have
// content) over a fixed list of properties, one line per element.
// Options (page.evaluate(normalize, {...})):
//   styles: false       no styles
//   stylesSkip: SEL     no styles for the elements inside an element that matches SEL (the
//                       rest are numbered without them)
//   body: true          <body>'s attributes and every child of <body> (scripts left out)
//                       instead of #root and the portals
//   checked: true       the .checked of each checkbox and radio
//   inlineFocus: true   " :focus" on the focused element's line instead of a "== focus" line
//   skipSvg: true       an <svg>'s line but not its children (icons: the fidelity suites)
//   dropEmptyText: true no line for an empty run of text
//   splitText: true     a line per text node; otherwise adjacent text nodes are one run, as
//                       React creates one node per JSX text child and parsed HTML merges them
//   dropClass: RE       the classes to leave out (a RegExp source; default "^htmx-"; null:
//                       only the theme-portal class)
//   skipPortals: SEL    leave out the children of <body> that match SEL
// pageOpts are the options of the suites that compare whole pages with values, checks and
// focus inline (content, forms, tables).
// diff lists the first differing lines of two such texts, line by line; for style lines, only
// the properties that differ. diffLines lists the differences of two texts with resync (lines
// added or removed), for longer texts.
export const normalize = (opts) => {
  opts = opts || {};
  const withStyles = opts.styles !== false;
  const drop = opts.dropClass === null ? null : new RegExp(opts.dropClass || "^htmx-");
  const kept = (c) => c && !(drop && drop.test(c)) && !/^openui-theme-portal-/.test(c);
  const idMap = new Map();
  const canon = (v) => v.replace(/(radix-)?_r_[0-9a-z]+_|«r[0-9a-z]+»|:r[0-9a-z]+:|oui-[A-Za-z0-9_-]+/g, (m) => {
    if (!idMap.has(m)) idMap.set(m, "ID" + idMap.size);
    return idMap.get(m);
  });
  const lines = [], els = [];
  const text = (t, pad) => { if (t.length || !opts.dropEmptyText) lines.push(pad + JSON.stringify(t)); };
  const walk = (n, depth) => {
    const pad = "  ".repeat(depth);
    if (n.nodeType === 3) { text(n.textContent, pad); return; }
    if (n.nodeType !== 1) return;
    if (opts.body && n.tagName === "SCRIPT") return;
    const attrs = [];
    for (const a of n.attributes) {
      if (a.name.startsWith("hx-") || a.name.startsWith("data-oui") || a.name === "sse-connect" || a.name === "sse-swap") continue;
      let v = a.value;
      if (a.name === "style") v = n.style.cssText.split(";").map((s) => s.trim()).filter(Boolean).sort().join("; ");
      if (a.name === "class") v = v.split(/\s+/).filter(kept).sort().join(" ");
      if (a.name === "class" && v === "") continue;
      if (/^(id|for|aria-controls|aria-labelledby|aria-describedby|clip-path|href|xlink:href|name|data-radix-.*)$/.test(a.name) || /url\(#/.test(v)) v = canon(v);
      attrs.push(a.name + "=" + JSON.stringify(v));
    }
    attrs.sort();
    let extra = "";
    if (opts.checked && n.tagName === "INPUT" && (n.type === "checkbox" || n.type === "radio")) extra += " .checked=" + n.checked;
    if (opts.inlineFocus && document.activeElement === n && n !== document.body) extra += " :focus";
    lines.push(pad + "<" + n.tagName.toLowerCase() + (attrs.length ? " " + attrs.join(" ") : "") + ">" + extra);
    els.push(n);
    if (n.tagName === "INPUT" || n.tagName === "TEXTAREA") lines.push(pad + "  .value=" + JSON.stringify(n.value));
    if (opts.skipSvg && n.tagName === "svg") return;
    if (opts.splitText) { for (const c of n.childNodes) walk(c, depth + 1); return; }
    let run = null;
    const flush = () => { if (run !== null) { text(run, pad + "  "); run = null; } };
    for (const c of n.childNodes) {
      if (c.nodeType === 3) { run = (run ?? "") + c.textContent; continue; }
      if (c.nodeType === 8) continue; // <!-- --> between text nodes of ours (internal/dom textSep)
      flush();
      walk(c, depth + 1);
    }
    flush();
  };
  const b = document.body;
  if (opts.body) {
    const battrs = [...b.attributes].filter((a) => !a.name.startsWith("hx-") && !a.name.startsWith("data-oui") && a.name !== "class")
      .map((a) => a.name + "=" + JSON.stringify(a.name === "style" ? b.style.cssText : a.value)).sort();
    lines.push("<body " + battrs.join(" ") + ">");
    for (const c of b.children) walk(c, 1);
  } else {
    walk(document.getElementById("root"), 0);
    for (const c of b.children) {
      if (c.id === "root" || /^(SCRIPT|STYLE|LINK|TEMPLATE)$/.test(c.tagName) || (opts.skipPortals && c.matches(opts.skipPortals))) continue;
      lines.push("== portal");
      walk(c, 0);
    }
  }
  if (!opts.inlineFocus) {
    const a = document.activeElement;
    let focus = "body";
    if (a && a !== document.body) {
      const all = [...document.querySelectorAll(a.tagName)];
      focus = a.tagName.toLowerCase() + "." + [...a.classList].filter(kept).sort().join(".") + "#" + all.indexOf(a) + " " + JSON.stringify((a.textContent || "").trim().slice(0, 30));
    }
    lines.push("== focus " + focus);
  }
  if (withStyles) {
    // Properties that decide what a person sees; values as getComputedStyle gives them.
    const props = ["display", "position", "top", "right", "bottom", "left", "z-index", "box-sizing", "width", "height",
      "min-width", "max-width", "min-height", "max-height", "margin-top", "margin-right", "margin-bottom", "margin-left",
      "padding-top", "padding-right", "padding-bottom", "padding-left",
      "border-top-width", "border-right-width", "border-bottom-width", "border-left-width",
      "border-top-style", "border-right-style", "border-bottom-style", "border-left-style",
      "border-top-color", "border-right-color", "border-bottom-color", "border-left-color",
      "border-top-left-radius", "border-top-right-radius", "border-bottom-right-radius", "border-bottom-left-radius",
      "color", "background-color", "background-image", "opacity", "visibility", "overflow-x", "overflow-y",
      "font-family", "font-size", "font-weight", "font-style", "line-height", "letter-spacing", "text-align",
      "text-decoration-line", "text-transform", "text-overflow", "white-space", "word-break", "vertical-align",
      "row-gap", "column-gap", "flex-direction", "flex-wrap", "flex-grow", "flex-shrink", "flex-basis",
      "align-items", "align-self", "justify-content", "grid-template-columns", "grid-template-rows",
      "box-shadow", "outline-style", "outline-width", "outline-color", "cursor", "pointer-events", "transform",
      "filter", "backdrop-filter", "clip-path", "object-fit", "list-style-type", "fill", "stroke", "stroke-width",
      "scroll-behavior", "user-select", "direction"];
    lines.push("== styles");
    // Sizes and offsets to the nearest pixel: text shaped as one node or as several (React's
    // {"+"}{value} children) can differ by 1/64 px, which no one sees; anything set in CSS
    // (padding, margins, borders, radii, fonts) compares exactly.
    const geom = /^(width|height|min-width|max-width|min-height|max-height|top|right|bottom|left)$/;
    // url(#id) in a computed value (a chart's clip-path) names a React id: canonical, as in the DOM.
    const val = (cs, p) => { const v = cs.getPropertyValue(p).replace(/url\("?#[^)]*\)/g, canon); return geom.test(p) ? v.replace(/-?\d+(\.\d+)?px/g, (m) => Math.round(parseFloat(m)) + "px") : v; };
    const one = (cs) => props.map((p) => p + ": " + val(cs, p)).join("; ");
    const shown = opts.stylesSkip ? els.filter((el) => !el.parentElement || !el.parentElement.closest(opts.stylesSkip)) : els;
    shown.forEach((el, i) => {
      const name = i + " " + el.tagName.toLowerCase() + ([...el.classList].some(kept) ? "." + [...el.classList].filter(kept).sort().join(".") : "");
      lines.push("style " + name + " { " + one(getComputedStyle(el)) + " }");
      for (const pe of ["::before", "::after"]) {
        const cs = getComputedStyle(el, pe);
        if (cs.content !== "none" && cs.content !== "normal") lines.push("style " + name + pe + " { content: " + cs.content + "; " + one(cs) + " }");
      }
    });
  }
  return lines.join("\n");
};

export const pageOpts = { styles: false, body: true, checked: true, inlineFocus: true, skipSvg: true, dropEmptyText: true };

export function diff(a, b) {
  const A = a.split("\n"), B = b.split("\n"), out = [];
  for (let i = 0; i < Math.max(A.length, B.length); i++) {
    if (A[i] === B[i]) continue;
    const sa = styleProps(A[i]), sb = styleProps(B[i]);
    if (sa && sb && sa.name === sb.name) {
      const d = Object.keys({ ...sa.p, ...sb.p }).filter((k) => sa.p[k] !== sb.p[k]).map((k) => `${k}: ${sa.p[k]} -> ${sb.p[k]}`);
      out.push(`@${i} style of ${sa.name}: ${d.join("; ")}`);
    } else out.push(`@${i}\n- ${A[i]}\n+ ${B[i]}`);
    if (out.length > 12) break;
  }
  return out.join("\n");
}

// styleProps parses a "style NAME { p: v; ... }" line of normalize into its name and properties.
function styleProps(l) {
  const m = l && l.match(/^style (.*?) \{ (.*) \}$/);
  if (!m) return null;
  const p = {};
  for (const kv of m[2].split("; ")) { const i = kv.indexOf(": "); p[kv.slice(0, i)] = kv.slice(i + 2); }
  return { name: m[1], p };
}

// diffLines lists lines removed ("- ", from a) and added ("+ ", in b), looking up to window
// lines ahead for the next match, and stops after max lines of output.
export function diffLines(a, b, { max = 60, window = 60 } = {}) {
  const A = a.split("\n"), B = b.split("\n"), out = [];
  let i = 0, j = 0;
  while (i < A.length || j < B.length) {
    if (A[i] === B[j]) { i++; j++; continue; }
    let found = false;
    for (let k = 1; k < window && !found; k++) {
      if (j + k < B.length && A[i] === B[j + k]) { for (let x = 0; x < k; x++) out.push("+ " + B[j + x]); j += k; found = true; }
      else if (i + k < A.length && A[i + k] === B[j]) { for (let x = 0; x < k; x++) out.push("- " + A[i + x]); i += k; found = true; }
    }
    if (!found) { if (i < A.length) out.push("- " + A[i++]); if (j < B.length) out.push("+ " + B[j++]); }
    if (out.length > max) { out.push("..."); break; }
  }
  return out.join("\n");
}

// canonJSON is JSON with object keys sorted, for comparing events and state.
export const canonJSON = (v) => JSON.stringify(v, (k, x) => (x && typeof x === "object" && !Array.isArray(x))
  ? Object.fromEntries(Object.keys(x).sort().map((kk) => [kk, x[kk]])) : x);

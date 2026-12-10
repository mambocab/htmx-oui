// Forms group: client behavior that upstream gets from React state, Radix primitives
// (Select, Checkbox, RadioGroup, Switch, Slider), react-day-picker and floating-ui. Values go to the
// server only through OUI.send on elements the server bound (oui-change, oui-commit...) or native
// clicks; everything else (open popovers, highlighted items, slider drags) stays here, like React
// component state.
(function () {
  "use strict";
  if (!window.OUI) return;
  var OUI = window.OUI;

  function el(tag, attrs, kids) {
    var e = document.createElement(tag);
    if (attrs) for (var k in attrs) if (attrs[k] != null && attrs[k] !== false) e.setAttribute(k, attrs[k] === true ? "" : attrs[k]);
    if (kids) for (var i = 0; i < kids.length; i++) if (kids[i] != null) e.appendChild(typeof kids[i] === "string" ? document.createTextNode(kids[i]) : kids[i]);
    return e;
  }
  function svg(html) { var t = document.createElement("template"); t.innerHTML = html; return t.content.firstChild; }
  var ICON = {
    check: '<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="lucide lucide-check openui-select-item-check-icon" aria-hidden="true"><path d="M20 6 9 17l-5-5"></path></svg>',
    alert: '<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="lucide lucide-circle-alert" aria-hidden="true"><circle cx="12" cy="12" r="10"></circle><line x1="12" x2="12" y1="8" y2="12"></line><line x1="12" x2="12.01" y1="16" y2="16"></line></svg>',
    chevronDown: '<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="lucide lucide-chevron-down openui-select-trigger-icon" aria-hidden="true"><path d="m6 9 6 6 6-6"></path></svg>'
  };
  var uid = 0;
  function newId() { return "oui-fm-" + (++uid); }
  function busy(d) { window.__fmBusy = (window.__fmBusy || 0) + d; }

  // Elements whose server morph must wait (open popovers, slider drags): OUI.preserve chain.
  var keep = new Set();
  var prevPreserve = OUI.preserve;
  OUI.preserve = function (oldNode, newNode) {
    if (keep.has(oldNode)) return false;
    return prevPreserve ? prevPreserve(oldNode, newNode) : true;
  };

  // Input / TextArea: React keeps a controlled field's value attribute (input) and default
  // value (textarea text) in sync with its state on every change. Fields in a Modal are in its
  // portal under <body>.
  document.addEventListener("input", function (e) {
    var t = e.target;
    if (t && t.matches && t.matches("input.openui-input, textarea.openui-textarea") &&
      t.closest("#root, body > [data-oui-portal-host]")) t.defaultValue = t.value;
  }, true);

  // floating-ui (computePosition with Radix Popper's middleware), strategy fixed.
  function sideOf(p) { return p.split("-")[0]; }
  function alignOf(p) { return p.split("-")[1] || ""; }
  function sideAxis(p) { var s = sideOf(p); return s === "top" || s === "bottom" ? "y" : "x"; }
  var OPP = { left: "right", right: "left", top: "bottom", bottom: "top", start: "end", end: "start" };
  function oppPlacement(p) { return p.replace(/left|right|top|bottom/g, function (m) { return OPP[m]; }); }
  function oppAlign(p) { return p.indexOf("start") >= 0 ? p.replace("start", "end") : p.replace("end", "start"); }
  function coordsFor(rects, p) {
    var r = rects.reference, f = rects.floating, s = sideOf(p), al = alignOf(p);
    var cx = r.x + r.width / 2 - f.width / 2, cy = r.y + r.height / 2 - f.height / 2, c;
    if (s === "top") c = { x: cx, y: r.y - f.height };
    else if (s === "bottom") c = { x: cx, y: r.y + r.height };
    else if (s === "right") c = { x: r.x + r.width, y: cy };
    else c = { x: r.x - f.width, y: cy };
    var vert = sideAxis(p) === "y", axis = vert ? "x" : "y", len = vert ? "width" : "height";
    var common = r[len] / 2 - f[len] / 2;
    if (al) c[axis] += common * (al === "end" ? 1 : -1);
    return c;
  }
  function overflowOf(x, y, rects, pad) {
    var vw = document.documentElement.clientWidth, vh = document.documentElement.clientHeight;
    return { top: 0 - y + pad, bottom: y + rects.floating.height - vh + pad, left: 0 - x + pad, right: x + rects.floating.width - vw + pad };
  }
  // position(reference, wrapper, opts) runs offset, shift(limitShift), flip, size, transformOrigin
  // like Radix PopperContent and applies the wrapper styles. Returns the placement.
  function position(ref, wrapper, o) {
    var pad = o.collisionPadding == null ? 0 : o.collisionPadding;
    var initial = o.side + (o.align && o.align !== "center" ? "-" + o.align : "");
    function rectsNow() {
      var r = ref.getBoundingClientRect();
      var cs = getComputedStyle(wrapper);
      var w = parseFloat(cs.width), h = parseFloat(cs.height);
      if (Math.round(w) !== wrapper.offsetWidth || Math.round(h) !== wrapper.offsetHeight) { w = wrapper.offsetWidth; h = wrapper.offsetHeight; }
      return { reference: { x: r.left, y: r.top, width: r.width, height: r.height }, floating: { x: 0, y: 0, width: w, height: h } };
    }
    var rects = rectsNow(), placement = initial, data = {}, resets = 0;
    var x, y;
    var c0 = coordsFor(rects, placement); x = c0.x; y = c0.y;
    var MW = [MWoffset, MWshift, MWflip, MWsize];
    for (var i = 0; i < MW.length; i++) {
      var mw = MW[i], res = mw(x, y);
      if (res.x != null) x = res.x;
      if (res.y != null) y = res.y;
      if (res.reset && resets < 50) {
        resets++;
        if (res.reset.placement) placement = res.reset.placement;
        if (res.reset.rects) rects = rectsNow();
        var c = coordsFor(rects, placement); x = c.x; y = c.y;
        i = -1;
      }
    }
    function MWoffset(x, y) {
      var s = sideOf(placement), al = alignOf(placement), vert = sideAxis(placement) === "y";
      var mainMulti = (s === "left" || s === "top") ? -1 : 1;
      var cross = 0;
      if (al) cross = al === "end" ? -(o.alignOffset || 0) : (o.alignOffset || 0);
      var main = o.sideOffset || 0;
      return vert ? { x: x + cross, y: y + main * mainMulti } : { x: x + main * mainMulti, y: y + cross };
    }
    function MWshift(x, y) {
      var ov = overflowOf(x, y, rects, pad);
      var cross = sideAxis(placement), main = cross === "y" ? "x" : "y";
      var coords = { x: x, y: y }, v = coords[main];
      var minV = v + ov[main === "y" ? "top" : "left"], maxV = v - ov[main === "y" ? "bottom" : "right"];
      v = Math.max(minV, Math.min(v, maxV));
      // limitShift()
      var len = main === "y" ? "height" : "width";
      var lmin = rects.reference[main] - rects.floating[len], lmax = rects.reference[main] + rects.reference[len];
      if (v < lmin) v = lmin; else if (v > lmax) v = lmax;
      coords[main] = v;
      data.shift = { enabled: main };
      return coords;
    }
    function MWflip(x, y) {
      var isBase = alignOf(initial) === "";
      var fallbacks = isBase ? [oppPlacement(initial)] : [oppAlign(initial), oppPlacement(initial), oppAlign(oppPlacement(initial))];
      var placements = [initial].concat(fallbacks);
      var ov = overflowOf(x, y, rects, pad);
      var s = sideOf(placement), overflows = [ov[s]];
      // getAlignmentSides
      var al = alignOf(placement), axisLen = sideAxis(placement) === "y" ? "width" : "height";
      var mainSide = sideAxis(placement) === "y" ? (al === "start" ? "right" : "left") : (al === "start" ? "bottom" : "top");
      if (rects.reference[axisLen] > rects.floating[axisLen]) mainSide = OPP[mainSide];
      overflows.push(ov[mainSide], ov[OPP[mainSide]]);
      var od = (data.flip && data.flip.overflows || []).concat([{ placement: placement, overflows: overflows }]);
      if (!overflows.every(function (v) { return v <= 0; })) {
        var next = ((data.flip && data.flip.index) || 0) + 1;
        if (placements[next]) { data.flip = { index: next, overflows: od }; return { reset: { placement: placements[next] } }; }
        var fit = od.filter(function (d) { return d.overflows[0] <= 0; }).sort(function (a, b) { return a.overflows[1] - b.overflows[1]; })[0];
        var rp = fit && fit.placement;
        if (!rp) {
          var best = od.map(function (d) { return [d.placement, d.overflows.filter(function (v) { return v > 0; }).reduce(function (a, v) { return a + v; }, 0)]; })
            .sort(function (a, b) { return a[1] - b[1]; })[0];
          rp = best && best[0];
        }
        if (rp && rp !== placement) return { reset: { placement: rp } };
      }
      return {};
    }
    function MWsize(x, y) {
      var ov = overflowOf(x, y, rects, pad);
      var s = sideOf(placement), w = rects.floating.width, h = rects.floating.height, hs, ws;
      if (s === "top" || s === "bottom") { hs = s; ws = alignOf(placement) === "end" ? "left" : "right"; }
      else { ws = s; hs = alignOf(placement) === "end" ? "top" : "bottom"; }
      var maxH = h - ov.top - ov.bottom, maxW = w - ov.left - ov.right;
      var aw = Math.min(w - ov[ws], maxW), ah = Math.min(h - ov[hs], maxH);
      if (data.shift && data.shift.enabled === "x") aw = maxW;
      if (data.shift && data.shift.enabled === "y") ah = maxH;
      var st = wrapper.style;
      st.setProperty("--radix-popper-available-width", aw + "px");
      st.setProperty("--radix-popper-available-height", ah + "px");
      st.setProperty("--radix-popper-anchor-width", rects.reference.width + "px");
      st.setProperty("--radix-popper-anchor-height", rects.reference.height + "px");
      var nw = wrapper.offsetWidth, nh = wrapper.offsetHeight;
      var cs = getComputedStyle(wrapper), cw = parseFloat(cs.width), ch = parseFloat(cs.height);
      if (Math.round(cw) === nw && Math.round(ch) === nh) { nw = cw; nh = ch; }
      if (nw !== w || nh !== h) return { reset: { rects: true } };
      return {};
    }
    // A transformed ancestor is the containing block of the fixed wrapper: coordinates are
    // relative to it (floating-ui getRectRelativeToOffsetParent).
    for (var cb = wrapper.parentElement; cb && cb !== document.body && cb !== document.documentElement; cb = cb.parentElement) {
      if (getComputedStyle(cb).transform !== "none") {
        var cr = cb.getBoundingClientRect();
        x -= cr.left + cb.clientLeft; y -= cr.top + cb.clientTop;
        break;
      }
    }
    var dpr = window.devicePixelRatio || 1;
    var rx = Math.round(x * dpr) / dpr, ry = Math.round(y * dpr) / dpr;
    wrapper.style.transform = "translate(" + rx + "px, " + ry + "px)";
    var alx = { start: "0%", center: "50%", end: "100%" }[alignOf(placement) || "center"];
    var s = sideOf(placement), origin;
    if (s === "bottom") origin = alx + " 0px";
    else if (s === "top") origin = alx + " " + rects.floating.height + "px";
    else if (s === "right") origin = "0px " + alx;
    else origin = rects.floating.width + "px " + alx;
    wrapper.style.setProperty("--radix-popper-transform-origin", origin);
    return placement;
  }

  // Radix modal layer side effects: focus guards, hideOthers (aria-hidden), scroll lock and
  // body pointer-events (DismissableLayer disableOutsidePointerEvents).
  var guards = 0, guardEls = [];
  function addGuards() {
    if (guards++ > 0) return;
    var mk = function () {
      var s = document.createElement("span");
      s.setAttribute("data-radix-focus-guard", "");
      s.tabIndex = 0;
      s.style.outline = "none"; s.style.opacity = "0"; s.style.position = "fixed"; s.style.pointerEvents = "none";
      return s;
    };
    guardEls = [mk(), mk()];
    document.body.insertAdjacentElement("afterbegin", guardEls[0]);
    document.body.insertAdjacentElement("beforeend", guardEls[1]);
  }
  function removeGuards() {
    if (--guards > 0) return;
    guardEls.forEach(function (g) { g.remove(); });
    guardEls = [];
  }
  // aria-hidden's hideOthers(target): everything outside target (and outside [aria-live] and
  // script elements) gets aria-hidden="true" + data-aria-hidden="true". Returns an undo function.
  function hideOthers(target) {
    var keepSet = new Set(), touched = [];
    var targets = [target].concat([].slice.call(document.body.querySelectorAll("[aria-live], script")));
    var stop = new Set(targets);
    targets.forEach(function k(n) { while (n && !keepSet.has(n) && n !== document.body) { keepSet.add(n); n = n.parentNode; } });
    (function deep(parent) {
      if (!parent || stop.has(parent)) return;
      [].forEach.call(parent.children, function (node) {
        if (keepSet.has(node)) deep(node);
        else {
          var attr = node.getAttribute("aria-hidden");
          var already = attr !== null && attr !== "false";
          if (!already) node.setAttribute("aria-hidden", "true");
          node.setAttribute("data-aria-hidden", "true");
          touched.push([node, already]);
        }
      });
    })(document.body);
    return function () {
      touched.forEach(function (t) {
        if (!t[1]) t[0].removeAttribute("aria-hidden");
        t[0].removeAttribute("data-aria-hidden");
      });
    };
  }
  var scrollLocks = 0, scrollStyle = null;
  var SCROLL_CSS = "\n  .with-scroll-bars-hidden {\n   overflow: hidden !important;\n   padding-right: 0px !important;\n  }\n  body[data-scroll-locked] {\n    overflow: hidden !important;\n    overscroll-behavior: contain;\n    position: relative !important;\n    padding-left: 0px;\n    padding-top: 0px;\n    padding-right: 0px;\n    margin-left:0;\n    margin-top:0;\n    margin-right: 0px !important;\n    \n  }\n  \n  .right-scroll-bar-position {\n    right: 0px !important;\n  }\n  \n  .width-before-scroll-bar {\n    margin-right: 0px !important;\n  }\n  \n  .right-scroll-bar-position .right-scroll-bar-position {\n    right: 0 !important;\n  }\n  \n  .width-before-scroll-bar .width-before-scroll-bar {\n    margin-right: 0 !important;\n  }\n  \n  body[data-scroll-locked] {\n    --removed-body-scroll-bar-size: 0px;\n  }\n";
  function lockScroll() {
    scrollLocks++;
    document.body.setAttribute("data-scroll-locked", String(scrollLocks));
    if (!scrollStyle) {
      scrollStyle = document.createElement("style");
      scrollStyle.type = "text/css";
      scrollStyle.textContent = SCROLL_CSS;
      document.head.appendChild(scrollStyle);
    }
  }
  function unlockScroll() {
    scrollLocks--;
    if (scrollLocks > 0) { document.body.setAttribute("data-scroll-locked", String(scrollLocks)); return; }
    document.body.removeAttribute("data-scroll-locked");
    if (scrollStyle) { scrollStyle.remove(); scrollStyle = null; }
  }
  var pe = 0, peOrig = "";
  function disablePointer() { if (pe++ === 0) { peOrig = document.body.style.pointerEvents; document.body.style.pointerEvents = "none"; } }
  function restorePointer() { if (--pe === 0) document.body.style.pointerEvents = peOrig; }

  // cfg: {items: [{v, l, disabled}], value, size, kind}; options decide the content variant.
  var openSelect = null;
  function selectOpen(trigger, cfg, opts) {
    if (openSelect) openSelect.close(false);
    opts = opts || {};
    var contentId = newId();
    var wrapper = el("div", { "data-radix-popper-content-wrapper": "", dir: "ltr" });
    wrapper.style.position = "fixed"; wrapper.style.left = "0px"; wrapper.style.top = "0px";
    wrapper.style.transform = "translate(0, -200%)"; wrapper.style.minWidth = "max-content";
    var content = el("div", { "data-side": "bottom", "data-align": "start", role: "listbox", id: contentId, "data-state": "open", dir: "ltr",
      "class": opts.contentClass || ("openui-select-content openui-select-content-" + (cfg.size || "md")), tabindex: "-1" });
    var cs = content.style;
    cs.boxSizing = "border-box";
    if (opts.style) for (var k in opts.style) cs[k] = opts.style[k];
    cs.setProperty("--radix-select-content-transform-origin", "var(--radix-popper-transform-origin)");
    cs.setProperty("--radix-select-content-available-width", "var(--radix-popper-available-width)");
    cs.setProperty("--radix-select-content-available-height", "var(--radix-popper-available-height)");
    cs.setProperty("--radix-select-trigger-width", "var(--radix-popper-anchor-width)");
    cs.setProperty("--radix-select-trigger-height", "var(--radix-popper-anchor-height)");
    cs.pointerEvents = "auto"; cs.display = "flex"; cs.flexDirection = "column"; cs.outline = "none";
    var styleEl = document.createElement("style");
    styleEl.textContent = "[data-radix-select-viewport]{scrollbar-width:none;-ms-overflow-style:none;-webkit-overflow-scrolling:touch;}[data-radix-select-viewport]::-webkit-scrollbar{display:none}";
    var viewport = el("div", { "data-radix-select-viewport": "", role: "presentation", "class": opts.viewportClass || "openui-select-viewport", "data-position": "popper" });
    viewport.style.position = "relative"; viewport.style.flex = "1 1 0%"; viewport.style.overflow = "hidden auto";
    var itemEls = [];
    cfg.items.forEach(function (it) {
      var tid = newId();
      var selected = it.v === cfg.value;
      var showTick = opts.showTick !== false;
      var item = el("div", { role: "option", "aria-labelledby": tid, "aria-selected": "false", "data-state": selected ? "checked" : "unchecked",
        "aria-disabled": it.disabled ? "true" : null, "data-disabled": it.disabled ? "" : null, tabindex: it.disabled ? null : "-1",
        "class": "openui-select-item " + (showTick ? "openui-select-item--with-tick" : "openui-select-item--without-tick") + (opts.itemClass ? " " + opts.itemClass : ""),
        "data-radix-collection-item": "" });
      if (showTick) {
        var w = el("span", { "class": "openui-select-item-check-wrapper" });
        if (selected) w.appendChild(el("span", { "aria-hidden": "true" }, [svg(ICON.check)]));
        item.appendChild(w);
      }
      item.appendChild(el("span", { id: tid }, [it.l]));
      item.__fmItem = it;
      itemEls.push(item);
      viewport.appendChild(item);
    });
    content.appendChild(styleEl);
    content.appendChild(viewport);
    wrapper.appendChild(content);
    var container = opts.container || document.body;
    container.appendChild(wrapper);
    wrapper.style.zIndex = getComputedStyle(content).zIndex;

    trigger.setAttribute("aria-expanded", "true");
    trigger.setAttribute("data-state", "open");
    trigger.setAttribute("aria-controls", contentId);
    keep.add(trigger);
    addGuards();
    var undoHide = hideOthers(content);
    lockScroll(); disablePointer();

    var place = function () {
      var p = position(trigger, wrapper, { side: "bottom", align: "start", sideOffset: opts.sideOffset == null ? 2 : opts.sideOffset,
        alignOffset: opts.alignOffset || 0, collisionPadding: 10 });
      content.setAttribute("data-side", sideOf(p));
      content.setAttribute("data-align", alignOf(p) || "center");
      trigger.setAttribute("data-radix-popper-side", sideOf(p));
      trigger.setAttribute("data-radix-popper-align", alignOf(p) || "center");
    };
    place();

    function setHighlight(item) {
      itemEls.forEach(function (x) {
        var on = x === item;
        if (on) x.setAttribute("data-highlighted", ""); else x.removeAttribute("data-highlighted");
        x.setAttribute("aria-selected", String(on && x.getAttribute("data-state") === "checked"));
      });
    }
    content.addEventListener("focusin", function (e) { setHighlight(itemEls.indexOf(e.target) >= 0 ? e.target : null); });
    content.addEventListener("focusout", function (e) { if (itemEls.indexOf(e.target) >= 0 && itemEls.indexOf(e.relatedTarget) < 0) setHighlight(null); });
    function focusFirst(list) {
      for (var i = 0; i < list.length; i++) {
        if (!list[i]) continue;
        list[i].focus({ preventScroll: true });
        if (document.activeElement === list[i]) return;
      }
    }
    var enabled = function () { return itemEls.filter(function (x) { return !x.__fmItem.disabled; }); };
    // Radix's selectedItem: the selected item, else the first enabled one.
    var selectedEl = itemEls.filter(function (x) { return x.__fmItem.v === cfg.value; })[0] || enabled()[0];
    focusFirst([selectedEl, content]);

    var search = "", searchTimer = 0;
    function typeahead(key) {
      search += key;
      clearTimeout(searchTimer);
      searchTimer = setTimeout(function () { search = ""; }, 1000);
      var items = enabled();
      var cur = document.activeElement;
      var isRep = search.length > 1 && search.split("").every(function (c) { return c === search[0]; });
      var q = isRep ? search[0] : search;
      var idx = Math.max(items.indexOf(cur), 0);
      var wrapped = items.map(function (_, i) { return items[(idx + i) % items.length]; });
      if (q.length === 1) wrapped = wrapped.filter(function (v) { return v !== cur; });
      var next = wrapped.filter(function (x) { return x.__fmItem.l.toLowerCase().indexOf(q.toLowerCase()) === 0; })[0];
      if (next && next !== cur) setTimeout(function () { next.focus(); });
    }
    content.addEventListener("keydown", function (e) {
      var mod = e.ctrlKey || e.altKey || e.metaKey;
      if (e.key === "Tab") e.preventDefault();
      if (!mod && e.key.length === 1) typeahead(e.key);
      if (["ArrowUp", "ArrowDown", "Home", "End"].indexOf(e.key) >= 0) {
        var nodes = enabled();
        if (e.key === "ArrowUp" || e.key === "End") nodes = nodes.slice().reverse();
        if (e.key === "ArrowUp" || e.key === "ArrowDown") nodes = nodes.slice(nodes.indexOf(e.target) + 1);
        setTimeout(function () { focusFirst(nodes); });
        e.preventDefault();
      }
      if (e.key === "Escape") { e.preventDefault(); close(true); }
    });
    itemEls.forEach(function (item) {
      var ptype = "touch";
      var it = item.__fmItem;
      item.addEventListener("pointerdown", function (e) { ptype = e.pointerType; });
      item.addEventListener("pointermove", function (e) {
        ptype = e.pointerType;
        if (it.disabled) { if (document.activeElement === item || itemEls.indexOf(document.activeElement) >= 0) content.focus({ preventScroll: true }); }
        else if (ptype === "mouse") item.focus({ preventScroll: true });
      });
      item.addEventListener("pointerleave", function () { if (item === document.activeElement) content.focus({ preventScroll: true }); });
      item.addEventListener("pointerup", function (e) { if (!it.disabled && ptype === "mouse") pick(it); });
      item.addEventListener("click", function () { if (!it.disabled && ptype !== "mouse") pick(it); });
      item.addEventListener("keydown", function (e) {
        if (it.disabled || e.target !== item) return;
        if (search !== "" && e.key === " ") return;
        if (e.key === " " || e.key === "Enter") pick(it);
        if (e.key === " ") e.preventDefault();
      });
    });
    // The pointerup that ends the opening press is ignored unless the pointer moved > 10px.
    var mv = null, up = null;
    if (opts.pointerPos) {
      var delta = { x: 0, y: 0 }, pos = opts.pointerPos;
      mv = function (e) { delta = { x: Math.abs(Math.round(e.pageX) - pos.x), y: Math.abs(Math.round(e.pageY) - pos.y) }; };
      up = function (e) {
        if (delta.x <= 10 && delta.y <= 10) e.preventDefault();
        else if (e.composedPath().indexOf(content) < 0) close(true);
        document.removeEventListener("pointermove", mv);
      };
      document.addEventListener("pointermove", mv);
      document.addEventListener("pointerup", up, { capture: true, once: true });
    }
    // DismissableLayer: pointer down outside (and outside the trigger) closes.
    var outside = function (e) { if (!content.contains(e.target)) { close(true); } };
    setTimeout(function () { if (!closed) document.addEventListener("pointerdown", outside, true); });
    var onBlurWin = function () { close(true); };
    window.addEventListener("blur", onBlurWin);
    window.addEventListener("resize", onBlurWin);

    function pick(it) {
      close(true);
      if (it.v !== cfg.value && opts.onPick) opts.onPick(it.v);
    }
    var closed = false;
    function close(focusTrigger) {
      if (closed) return;
      closed = true;
      openSelect = null;
      document.removeEventListener("pointerdown", outside, true);
      if (mv) { document.removeEventListener("pointermove", mv); document.removeEventListener("pointerup", up, true); }
      window.removeEventListener("blur", onBlurWin);
      window.removeEventListener("resize", onBlurWin);
      wrapper.remove();
      undoHide(); removeGuards(); unlockScroll(); restorePointer();
      keep.delete(trigger);
      trigger.setAttribute("aria-expanded", "false");
      trigger.setAttribute("data-state", "closed");
      trigger.removeAttribute("aria-controls");
      trigger.removeAttribute("data-radix-popper-side");
      trigger.removeAttribute("data-radix-popper-align");
      // FocusScope's unmount auto-focus runs in a setTimeout(0), i.e. after the default action of
      // the pointerdown/mousedown that closed the layer.
      if (focusTrigger) setTimeout(function () { trigger.focus({ preventScroll: true }); });
    }
    openSelect = { close: close, trigger: trigger };
    return openSelect;
  }

  // Trigger behavior (SelectTrigger): open on mouse pointerdown / other click / OPEN_KEYS,
  // typeahead selection while closed. getCfg() reads the current config; onPick posts the value.
  function selectTrigger(trigger, getCfg, onPick, extra) {
    var ptype = "touch", search = "", timer = 0;
    function open(pos) {
      if (trigger.disabled) return;
      search = "";
      var cfg = getCfg();
      var o = { onPick: onPick, pointerPos: pos };
      if (extra) for (var k in extra()) o[k] = extra()[k];
      selectOpen(trigger, cfg, o);
    }
    trigger.addEventListener("pointerdown", function (e) {
      ptype = e.pointerType;
      if (e.target.hasPointerCapture && e.target.hasPointerCapture(e.pointerId)) e.target.releasePointerCapture(e.pointerId);
      if (e.button === 0 && !e.ctrlKey && e.pointerType === "mouse") {
        open({ x: Math.round(e.pageX), y: Math.round(e.pageY) });
        e.preventDefault();
      }
    });
    trigger.addEventListener("click", function () { trigger.focus(); if (ptype !== "mouse") open(null); });
    trigger.addEventListener("keydown", function (e) {
      var typing = search !== "";
      var mod = e.ctrlKey || e.altKey || e.metaKey;
      if (!mod && e.key.length === 1) {
        search += e.key;
        clearTimeout(timer);
        timer = setTimeout(function () { search = ""; }, 1000);
        var cfg = getCfg();
        var items = cfg.items.filter(function (i) { return !i.disabled; });
        var cur = items.filter(function (i) { return i.v === cfg.value; })[0];
        var isRep = search.length > 1 && search.split("").every(function (c) { return c === search[0]; });
        var q = isRep ? search[0] : search;
        var idx = Math.max(items.indexOf(cur), 0);
        var wrapped = items.map(function (_, i) { return items[(idx + i) % items.length]; });
        if (q.length === 1) wrapped = wrapped.filter(function (v) { return v !== cur; });
        var next = wrapped.filter(function (i) { return i.l.toLowerCase().indexOf(q.toLowerCase()) === 0; })[0];
        if (next && next !== cur && next.v !== cfg.value) onPick(next.v);
      }
      if (typing && e.key === " ") return;
      if (["Enter", " ", "ArrowUp", "ArrowDown"].indexOf(e.key) >= 0) { open(null); e.preventDefault(); }
    });
  }

  // Select (genui-lib): the server renders the trigger with data-oui-select; picks post oui-change.
  OUI.behavior("button[data-oui-select]", function (t) {
    var cfg = function () { return JSON.parse(t.getAttribute("data-oui-select")); };
    if ((cfg().kind || "").indexOf("slider") === 0) return; // SliderBlock's selects: the slider widget
    if (t.__fmSel) return;
    t.__fmSel = true;
    selectTrigger(t, function () {
      var c = cfg();
      return { items: c.items, value: c.value, size: c.size };
    }, function (v) { OUI.send(t, "change", "j:" + JSON.stringify(v)); }); // "j:" so an option value is never read as JSON
  });

  // Radix Checkbox: Enter does not toggle (WAI-ARIA). Space/click are native button clicks.
  document.addEventListener("keydown", function (e) {
    var t = e.target;
    if (e.key === "Enter" && t && t.matches && t.matches("#root button[role=checkbox], #root button[role=radio]")) e.preventDefault();
  }, true);

  // Radix RadioGroup roving focus: the group is the tab stop until an item takes focus;
  // arrows move focus (looping) and check the focused item.
  OUI.behavior("#root [role=radiogroup].openui-radio-group", function (g) {
    if (g.__fmRadio) { radioApply(g); return; }
    g.__fmRadio = true;
    var items = function () { return [].slice.call(g.querySelectorAll("button[role=radio]")); };
    g.addEventListener("focus", function (e) {
      if (e.target !== g || g.__fmMouse) return;
      var its = items().filter(function (b) { return !b.disabled; });
      var active = its.filter(function (b) { return b.getAttribute("data-state") === "checked"; })[0];
      var cur = its.filter(function (b) { return b.id === g.__fmStop; })[0];
      var target = active || cur || its[0];
      if (target) target.focus({ preventScroll: true });
    });
    g.addEventListener("mousedown", function () { g.__fmMouse = true; setTimeout(function () { g.__fmMouse = false; }); });
    g.addEventListener("focusin", function (e) {
      if (e.target.getAttribute && e.target.getAttribute("role") === "radio") { g.__fmStop = e.target.id; radioApply(g); }
    });
    g.addEventListener("keydown", function (e) {
      var t = e.target;
      if (!t.getAttribute || t.getAttribute("role") !== "radio") return;
      var keys = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1, Home: "first", End: "last", PageUp: "first", PageDown: "last" };
      var k = keys[e.key];
      if (k === undefined || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
      e.preventDefault();
      var its = items().filter(function (b) { return !b.disabled; });
      var i = its.indexOf(t), next;
      if (k === "first") next = its[0];
      else if (k === "last") next = its[its.length - 1];
      else next = its[(i + k + its.length) % its.length];
      // RovingFocusGroup focuses in a setTimeout; the radio then checks itself on focus only if an
      // arrow key is still held (Radix's isArrowKeyPressedRef, reset on keyup).
      if (next) setTimeout(function () { next.focus(); });
    });
    g.addEventListener("focusin", function (e) {
      var t = e.target;
      if (radioArrowDown && t.getAttribute && t.getAttribute("role") === "radio" && t.getAttribute("data-state") !== "checked") t.click();
    });
  });
  var radioArrowDown = false;
  document.addEventListener("keydown", function (e) { radioArrowDown = /^Arrow(Up|Down|Left|Right)$/.test(e.key); });
  document.addEventListener("keyup", function () { radioArrowDown = false; });
  function radioApply(g) {
    if (!g.__fmStop) return;
    var its = [].slice.call(g.querySelectorAll("button[role=radio]"));
    its.forEach(function (b) { b.setAttribute("tabindex", b.id === g.__fmStop ? "0" : "-1"); });
  }

  // SliderBlock + Radix Slider. The server renders the block for SliderBlock's `value` (the
  // committed field value, or the local value this widget reports with oui-local). Here: Radix's
  // pointer/keyboard logic, the ValueInputs' text, the discrete Selects, and the commits
  // (onValueCommit right away from Radix, and SliderBlock's 200ms debounced one).
  var compactFmt = null;
  function fmtNum(n) {
    if (n === undefined) return "";
    if (n >= 1000) {
      compactFmt = compactFmt || new Intl.NumberFormat("en-US", { notation: "compact", compactDisplay: "short" });
      return compactFmt.format(n).toLowerCase();
    }
    return String(n);
  }
  function decimals(v) {
    if (!Number.isFinite(v)) return 0;
    var s = v.toString();
    if (s.indexOf("e") >= 0) { var p = s.split("e"); return Math.max(0, (p[0].split(".")[1] || "").length - Number(p[1])); }
    var d = s.split(".")[1];
    return d ? d.length : 0;
  }
  function roundTo(v, d) { var r = Math.pow(10, d); return Math.round(v * r) / r; }
  function clamp(v, lo, hi) { return Math.min(hi, Math.max(lo, v)); }
  function pct(v, min, max) { return clamp(100 / (max - min) * (v - min), 0, 100); }
  function nextStepValue(value, min, step, dir, mult) {
    var dc = decimals(step), from = (value - min) / step, near = Math.round(from), n;
    if (roundTo(near * step + min, dc) === roundTo(value, dc)) n = near + mult * dir;
    else n = dir > 0 ? Math.ceil(from) : Math.floor(from);
    return roundTo(n * step + min, dc);
  }

  OUI.behavior("#root .openui-slider-block[data-oui-slider]", function (b) {
    if (b.__fmSl) { if (!b.__fmSl.pending && !b.__fmSl.drag) b.__fmSl.values = null; return; }
    var st = b.__fmSl = { values: null, pending: 0, drag: false, index: 0, timer: 0 };
    var cfg = function () { return JSON.parse(b.getAttribute("data-oui-slider")); };
    var vals = function () { return st.values || cfg().value; };
    var root = function () { return b.querySelector(".openui-slider-root"); };
    var thumbs = function () { return [].slice.call(b.querySelectorAll(".openui-slider-root [role=slider]")); };
    b.addEventListener("htmx:afterRequest", function () { if (st.pending > 0) st.pending--; });
    function send(kind, v) { st.pending++; OUI.send(b, kind, "j:" + JSON.stringify(v)); }

    // SliderBlock.setValueAndCommit
    function setLocal(v) {
      st.values = v.slice();
      paint();
      send("local", v);
      if (st.timer) clearTimeout(st.timer); else busy(1);
      st.timer = setTimeout(function () { st.timer = 0; busy(-1); send("commit", v); }, 200);
    }
    // Radix updateValues → onValueChange (sorted copy) / onValueCommit.
    function update(value, at, commit) {
      var c = cfg(), cur = vals();
      var dc = decimals(c.step);
      var next = clamp(roundTo(Math.round((value - c.min) / c.step) * c.step + c.min, dc), c.min, c.max);
      var nv = cur.slice(); nv[at] = next; nv.sort(function (x, y) { return x - y; });
      for (var i = 0; i + 1 < nv.length; i++) if (nv[i + 1] - nv[i] < c.step) return;
      st.index = nv.indexOf(next);
      if (String(nv) === String(cur)) return;
      if (commit) send("commit", nv);
      var th = thumbs()[st.index];
      if (th) th.focus({ preventScroll: true });
      setLocal(nv.slice().sort(function (x, y) { return x - y; }));
    }
    // Optimistic repaint of the Radix part while the server catches up (the root is kept during
    // a drag).
    function paint() {
      var c = cfg(), v = st.values, r = root();
      if (!r || !v) return;
      var ps = v.map(function (x) { return pct(x, c.min, c.max); });
      var range = r.querySelector(".openui-slider-range");
      if (range) {
        range.style.left = (v.length > 1 ? Math.min.apply(null, ps) : 0) + "%";
        range.style.right = (100 - Math.max.apply(null, ps)) + "%";
        range.classList.toggle("openui-slider-range--at-min", v.length <= 1 && v[0] === c.min);
      }
      thumbs().forEach(function (th, i) {
        if (v[i] === undefined) return;
        th.parentNode.style.left = "calc(" + ps[i] + "% + 0px)";
        th.setAttribute("aria-valuenow", String(v[i]));
        var bub = th.querySelector(".openui-slider-thumb-value");
        if (bub) bub.textContent = fmtNum(v[i]);
      });
      // The block's number fields show the same values (a field being edited keeps its text).
      [].forEach.call(b.querySelectorAll("input.openui-slider-block__input"), function (inp, i) {
        if (v[i] !== undefined && inp !== document.activeElement) inp.value = inp.defaultValue = String(v[i]);
      });
      [].forEach.call(r.querySelectorAll(".openui-slider-dots-dot"), function (d, i) {
        var x = c.min + c.step * i;
        d.classList.toggle("openui-slider-dots-dot--active", v.length > 1 ? x >= v[0] && x <= v[1] : x <= v[0]);
      });
    }
    function fromPointer(r, x) {
      var c = cfg(), rect = st.rect || r.getBoundingClientRect();
      st.rect = rect;
      if (rect.width === 0 || c.max === c.min) return c.min;
      return c.min + (c.max - c.min) / rect.width * (x - rect.left);
    }

    b.addEventListener("pointerdown", function (e) {
      var r = root();
      if (!r || !r.contains(e.target) || cfg().disabled) return;
      st.before = vals().slice();
      e.target.setPointerCapture(e.pointerId);
      e.preventDefault();
      st.drag = true; keep.add(r);
      if (e.target.getAttribute("role") === "slider") { e.target.focus({ preventScroll: true }); return; }
      var value = fromPointer(r, e.clientX), cur = vals(), at = 0;
      if (cur.length > 1) {
        var ds = cur.map(function (x) { return Math.abs(x - value); });
        at = ds.indexOf(Math.min.apply(null, ds));
      }
      update(value, at, false);
    });
    b.addEventListener("pointermove", function (e) {
      if (!e.target.hasPointerCapture || !e.target.hasPointerCapture(e.pointerId)) return;
      update(fromPointer(root(), e.clientX), st.index, false);
    });
    b.addEventListener("pointerup", function (e) {
      if (!e.target.hasPointerCapture || !e.target.hasPointerCapture(e.pointerId)) return;
      e.target.releasePointerCapture(e.pointerId);
      st.rect = null;
      var r = root();
      st.drag = false; keep.delete(r);
      if (String(vals()) !== String(st.before)) send("commit", vals());
    });
    b.addEventListener("focusin", function (e) {
      var i = thumbs().indexOf(e.target);
      if (i >= 0) st.index = i;
    });
    var BACK = ["Home", "PageDown", "ArrowDown", "ArrowLeft"];
    b.addEventListener("keydown", function (e) {
      var r = root();
      if (!r || !r.contains(e.target)) return;
      var c = cfg();
      if (e.key === "Home") { if (!c.disabled) update(c.min, 0, true); e.preventDefault(); }
      else if (e.key === "End") { if (!c.disabled) update(c.max, vals().length - 1, true); e.preventDefault(); }
      else if (/^(PageUp|PageDown|Arrow(Up|Down|Left|Right))$/.test(e.key)) {
        if (!c.disabled) {
          var mult = /^Page/.test(e.key) || (e.shiftKey && /^Arrow/.test(e.key)) ? 10 : 1;
          var dir = BACK.indexOf(e.key) >= 0 ? -1 : 1;
          update(nextStepValue(vals()[st.index], c.min, c.step, dir, mult), st.index, true);
        }
        e.preventDefault();
      }
    });

    // ValueInput: text is local while focused; numbers update the value.
    b.addEventListener("input", function (e) {
      var t = e.target;
      if (!t.hasAttribute || !t.hasAttribute("data-oui-slider-input")) return;
      t.defaultValue = t.value;
      var n = Number(t.value);
      if (isNaN(n)) return;
      var c = cfg(), cur = vals(), idx = Number(t.getAttribute("data-oui-slider-input"));
      if (cur.length > 1) setLocal(idx === 0 ? [n, cur[1] === undefined ? c.max : cur[1]] : [cur[0] === undefined ? c.min : cur[0], n]);
      else setLocal([n]);
    });
    b.addEventListener("focusout", function (e) {
      var t = e.target;
      if (!t.hasAttribute || !t.hasAttribute("data-oui-slider-input")) return;
      var c = cfg(), cur = vals(), idx = Number(t.getAttribute("data-oui-slider-input"));
      var v = cur[idx] === undefined ? (idx === 0 ? c.min : c.max) : cur[idx];
      t.value = t.defaultValue = String(v);
    });

    // Discrete: the Selects.
    [].forEach.call(b.querySelectorAll("button[data-oui-select]"), function (t) { wireSliderSelect(b, t, st, setLocal, cfg, vals); });
  });
  // Triggers are replaced when the header re-renders (is-single ↔ is-range never changes, but be safe).
  OUI.behavior("#root .openui-slider-block button[data-oui-select]", function (t) {
    var b = t.closest(".openui-slider-block");
    if (b && b.__fmSl && b.__fmSl.wire) b.__fmSl.wire(t);
  });
  function wireSliderSelect(b, t, st, setLocal, cfg, vals) {
    st.wire = function (t2) { wireSliderSelect(b, t2, st, setLocal, cfg, vals); };
    if (t.__fmSel) return;
    t.__fmSel = true;
    var scfg = function () { return JSON.parse(t.getAttribute("data-oui-select")); };
    selectTrigger(t, function () { var s = scfg(); return { items: s.items, value: s.value, size: s.size }; }, function (v) {
      var c = cfg(), cur = vals(), n = Number(v), kind = scfg().kind, nv;
      if (cur.length > 1) {
        nv = kind === "slider0" ? [n, cur[1] === undefined ? c.max : cur[1]] : [cur[0] === undefined ? c.min : cur[0], n];
        nv.sort(function (x, y) { return x - y; });
      } else nv = [n];
      setLocal(nv);
    });
  }

  // DatePicker: FloatingDatePickerRenderer + Calendar (react-day-picker 9, captionLayout
  // "dropdown", startMonth 1900-01, endMonth 2100-12, layout "fullscreen"). The server renders
  // the floating input; this builds the calendar portal (floating-ui: absolute, bottom-start,
  // offset(5), flip()) and posts open state (oui-open) and selections (oui-select).
  var MONTHS = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
  var DAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
  var dl = {
    som: function (d) { return new Date(d.getFullYear(), d.getMonth(), 1); },
    sod: function (d) { return new Date(d.getFullYear(), d.getMonth(), d.getDate()); },
    addDays: function (d, n) { var r = new Date(d.getTime()); r.setDate(r.getDate() + n); return r; },
    addMonths: function (d, n) {
      var r = new Date(d.getTime()), day = r.getDate();
      var t = new Date(r.getTime()); t.setDate(1); t.setMonth(r.getMonth() + n);
      var dim = new Date(t.getFullYear(), t.getMonth() + 1, 0).getDate();
      t.setDate(Math.min(day, dim));
      return t;
    },
    sow: function (d) { var r = dl.sod(d); r.setDate(r.getDate() - r.getDay()); return r; },
    eow: function (d) { var r = dl.sod(d); r.setDate(r.getDate() + (6 - r.getDay())); r.setHours(23, 59, 59, 999); return r; },
    sameDay: function (a, b) { return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate(); },
    sameMonth: function (a, b) { return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth(); },
    diffDays: function (a, b) {
      return Math.round((Date.UTC(a.getFullYear(), a.getMonth(), a.getDate()) - Date.UTC(b.getFullYear(), b.getMonth(), b.getDate())) / 864e5);
    },
    yyyy: function (y) { var s = String(Math.abs(y)); while (s.length < 4) s = "0" + s; return (y < 0 ? "-" : "") + s; },
    pad2: function (n) { return n < 10 ? "0" + n : String(n); },
    iso: function (d) { return dl.yyyy(d.getFullYear()) + "-" + dl.pad2(d.getMonth() + 1) + "-" + dl.pad2(d.getDate()); },
    monthId: function (d) { return dl.yyyy(d.getFullYear()) + "-" + dl.pad2(d.getMonth() + 1); },
    ord: function (n) { var t = n % 100; if (t > 10 && t < 14) return n + "th"; return n + ({ 1: "st", 2: "nd", 3: "rd" }[n % 10] || "th"); },
    pppp: function (d) { return DAYS[d.getDay()] + ", " + MONTHS[d.getMonth()] + " " + dl.ord(d.getDate()) + ", " + dl.yyyy(d.getFullYear()); },
    caption: function (d) { return MONTHS[d.getMonth()] + " " + dl.yyyy(d.getFullYear()); }
  };
  var NAV_START = new Date(1900, 0, 1), NAV_END = new Date(2100, 11, 31);
  // date-fns toDate: strings and numbers go through new Date(); anything else is Invalid Date.
  function toDate(raw) {
    if (typeof raw === "string" || typeof raw === "number") return new Date(raw);
    return new Date(NaN);
  }
  function valid(d) { return d && !isNaN(d.getTime()); }
  var dSame = function (a, b) { return valid(a) && valid(b) && dl.sameDay(a, b); };
  function rangeIncludes(range, date, excludeEnds) {
    var from = range.from && toDate(range.from.raw), to = range.to && toDate(range.to.raw);
    if (range.from && range.to) {
      if (dl.diffDays(to, from) < 0) { var t = from; from = to; to = t; }
      var e = excludeEnds ? 1 : 0;
      return dl.diffDays(date, from) >= e && dl.diffDays(to, date) >= e;
    }
    if (!excludeEnds && range.to) return dSame(to, date);
    if (!excludeEnds && range.from) return dSame(from, date);
    return false;
  }
  // Endpoint {raw, date: isDate} wrappers keep track of what is a Date (ISO string) and what is a
  // value the program gave (kept as is), like upstream's mixed Date/string ranges.
  function endpoint(raw, isDate) { return lTruthy(raw) ? { raw: raw, isDate: isDate } : null; }
  function lTruthy(v) { return !!v; }
  function selectionOf(cfg) {
    var keys = cfg.keys || [];
    if (cfg.mode === "range") {
      var v = cfg.v;
      if (!v || typeof v !== "object" || Array.isArray(v)) return { raw: v, range: null, isRange: false };
      return { raw: v, isRange: "from" in v, range: { from: endpoint(v.from, keys.indexOf("from") >= 0), to: endpoint(v.to, keys.indexOf("to") >= 0) } };
    }
    return { raw: cfg.v };
  }
  function addToRange(date, range) {
    var from = range && range.from, to = range && range.to, nd = { raw: date.toISOString(), isDate: true };
    var F = from && toDate(from.raw), T = to && toDate(to.raw);
    if (!from && !to) return { from: nd, to: nd };
    if (from && !to) {
      if (dSame(F, date)) return { from: from, to: nd };
      if (date < F) return { from: nd, to: from };
      return { from: from, to: nd };
    }
    if (from && to) {
      if (dSame(F, date) && dSame(T, date)) return undefined;
      if (dSame(F, date)) return { from: from, to: nd };
      if (dSame(T, date)) return { from: nd, to: nd };
      if (date < F) return { from: nd, to: to };
      if (date > F) return { from: from, to: nd };
      if (date > T) return { from: from, to: nd };
      throw new Error("Invalid range");
    }
    return undefined; // !from && to: none of addToRange's branches
  }

  var pickers = [];
  OUI.behavior("#root .openui-date-picker-renderer-floating-container[data-oui-date]", function (box) {
    pickers = pickers.filter(function (p) { if (document.contains(p.box)) return true; p.close(false); return false; });
    if (box.__fmDate) { box.__fmDate.refresh(); return; }
    var st = box.__fmDate = { box: box, open: false, pending: 0, renders: 0, sel: null, sizes: null };
    pickers.push(st);
    var cfg = function () { return JSON.parse(box.getAttribute("data-oui-date")); };
    var portal = null, cal = null, ro = null, roTimer = 0, menu = null;
    box.addEventListener("htmx:afterRequest", function () { if (st.pending > 0) st.pending--; });
    function send(kind, v) { st.pending++; OUI.send(box, kind, v); }
    function current() { return st.sel || cfg(); }

    function setOpenClasses(open) {
      var inp = box.querySelector(".openui-date-picker-renderer-floating-input-container");
      if (inp) {
        inp.classList.toggle("openui-date-picker-renderer-floating-input-container-open", open);
        inp.classList.toggle("openui-date-picker-renderer-floating-input-container-not-open", !open);
        var ic = inp.querySelector("svg");
        if (ic) ic.classList.toggle("openui-date-picker-renderer-floating-input-container-icon", open);
      }
      var ref = box.querySelector(".openui-date-picker-renderer-floating-reference");
      if (open && !ref) box.appendChild(el("div", { "class": "openui-date-picker-renderer-floating-reference" }));
      if (!open && ref) ref.remove();
    }
    function onOutside(e) {
      var t = e.target;
      if ((menu && menu.contains(t)) || box.contains(t)) return;
      setOpen(false, true);
    }
    function setOpen(open, report) {
      if (open === st.open) return;
      st.open = open;
      setOpenClasses(open);
      if (open) {
        cal = { month: dl.som(new Date()), focused: null, last: null };
        st.renders = 0;
        portal = el("div", { "class": "openui-date-picker-renderer-floating-content" });
        portal.style.position = "absolute"; portal.style.left = "0px"; portal.style.top = "0px";
        portal.style.transform = "translate(0px, 0px)"; portal.style.width = "fit-content";
        menu = portal;
        portal.appendChild(el("div", { "class": "openui-date-picker-renderer-floating-menu" }, [
          el("div", { "class": "openui-date-picker-renderer-" + (cfg().mode === "range" ? "range" : "single") + "-mode" }, [
            el("div", { "class": "openui-calendar-container" })])]));
        document.body.appendChild(portal);
        wire(portal);
        render(true);
        document.body.addEventListener("mousedown", onOutside);
        document.body.addEventListener("touchstart", onOutside);
        window.addEventListener("resize", reposition); window.addEventListener("scroll", reposition, true);
        lastRef = ""; requestAnimationFrame(watch);
      } else {
        if (openSelect && portal && (portal.contains(openSelect.trigger) || !document.contains(openSelect.trigger))) openSelect.close(false);
        if (ro) { ro.disconnect(); ro = null; }
        clearTimeout(roTimer);
        if (portal) portal.remove();
        portal = null; menu = null; cal = null;
        document.body.removeEventListener("mousedown", onOutside);
        document.body.removeEventListener("touchstart", onOutside);
        window.removeEventListener("resize", reposition); window.removeEventListener("scroll", reposition, true);
      }
      if (report) send("open", open ? "1" : "");
    }
    st.close = function () { setOpen(false, false); };
    box.addEventListener("click", function (e) {
      var inp = e.target.closest && e.target.closest(".openui-date-picker-renderer-floating-input-container");
      if (!inp || !box.contains(inp)) return;
      e.stopPropagation();
      setOpen(!st.open, true);
    });
    st.refresh = function () {
      if (!st.pending) st.sel = null;
      var c = cfg();
      if (!st.pending && c.open !== st.open) setOpen(c.open, false);
      else setOpenClasses(st.open);
      if (st.open) render(false);
    };

    // floating-ui computePosition(reference, floating, {strategy: "absolute", placement:
    // "bottom-start", middleware: [offset(5), flip()]}).
    function place() {
      var ref = box.querySelector(".openui-date-picker-renderer-floating-reference");
      if (!ref || !portal) return;
      var r = ref.getBoundingClientRect();
      var cs = getComputedStyle(portal), w = parseFloat(cs.width), h = parseFloat(cs.height);
      if (Math.round(w) !== portal.offsetWidth || Math.round(h) !== portal.offsetHeight) { w = portal.offsetWidth; h = portal.offsetHeight; }
      var rects = { reference: { x: r.left, y: r.top, width: r.width, height: r.height }, floating: { x: 0, y: 0, width: w, height: h } };
      var initial = "bottom-start", placements = [initial, "bottom-end", "top-start", "top-end"];
      var od = [], idx = 0, placement = initial, x, y;
      for (var guard = 0; guard < 10; guard++) {
        var c = coordsFor(rects, placement);
        var s = sideOf(placement);
        x = c.x; y = c.y + (s === "top" ? -5 : 5);
        var ov = overflowOf(x, y, rects, 0);
        var al = alignOf(placement), mainSide = al === "start" ? "right" : "left";
        if (rects.reference.width > rects.floating.width) mainSide = OPP[mainSide];
        var overflows = [ov[s], ov[mainSide], ov[OPP[mainSide]]];
        od.push({ placement: placement, overflows: overflows });
        if (overflows.every(function (v) { return v <= 0; })) break;
        idx++;
        if (placements[idx]) { placement = placements[idx]; continue; }
        var fit = od.filter(function (d) { return d.overflows[0] <= 0; }).sort(function (a, b) { return a.overflows[1] - b.overflows[1]; })[0];
        var rp = fit && fit.placement;
        if (!rp) {
          rp = od.map(function (d) { return [d.placement, d.overflows.filter(function (v) { return v > 0; }).reduce(function (a, v) { return a + v; }, 0)]; })
            .sort(function (a, b) { return a[1] - b[1]; })[0][0];
        }
        if (rp === placement) break;
        placement = rp;
        c = coordsFor(rects, placement); s = sideOf(placement);
        x = c.x; y = c.y + (s === "top" ? -5 : 5);
        break;
      }
      x += window.scrollX; y += window.scrollY;
      var dpr = window.devicePixelRatio || 1;
      var tf = "translate(" + Math.round(x * dpr) / dpr + "px, " + Math.round(y * dpr) / dpr + "px)";
      if (portal.style.transform === tf) return false;
      portal.style.transform = tf;
      return true;
    }
    // useFloating keeps the position in React state: every new position re-renders
    // FloatingDatePicker and so the Calendar, whose dropdowns are remounted (closing an open one).
    function reposition() {
      if (!portal || rendering) return;
      if (place()) {
        if (openSelect && portal.contains(openSelect.trigger)) openSelect.close(false);
        st.renders++;
        render(true);
      }
    }
    var lastRef = "";
    function watch() {
      if (!portal) return;
      var ref = box.querySelector(".openui-date-picker-renderer-floating-reference");
      if (ref) {
        var r = ref.getBoundingClientRect(), k = r.left + "," + r.top + "," + portal.offsetWidth + "," + portal.offsetHeight;
        if (k !== lastRef) { lastRef = k; reposition(); }
      }
      requestAnimationFrame(watch);
    }

    function isEqualTo(a, b) { return a && b && dl.sameDay(a.date, b.date) && dl.sameMonth(a.dm, b.dm); }
    function selection() { return selectionOf(current()); }
    function isSelected(sel, date) {
      if (current().mode === "range") return !!sel.range && rangeIncludes(sel.range, date, false);
      return lTruthy(sel.raw) ? dSame(toDate(sel.raw), date) : false;
    }
    function days() {
      var M = cal.month, start = dl.sow(M), end = dl.eow(new Date(M.getFullYear(), M.getMonth() + 1, 0));
      var n = dl.diffDays(end, start), out = [];
      for (var i = 0; i <= n; i++) {
        var d = dl.addDays(start, i);
        out.push({ date: d, dm: M, outside: !dl.sameMonth(d, M), hidden: !dl.sameMonth(d, M) || d < NAV_START || d > NAV_END });
      }
      return out;
    }
    function focusTarget(ds, sel) {
      var target = null, pr = -1, today = new Date();
      ds.forEach(function (day) {
        if (day.hidden || day.outside) return;
        if (isEqualTo(cal.last, day) && pr < 2) { target = day; pr = 2; }
        else if (isSelected(sel, day.date) && pr < 1) { target = day; pr = 1; }
        else if (dl.sameDay(day.date, today) && pr < 0) { target = day; pr = 0; }
      });
      return target || ds.filter(function (d) { return !d.hidden && !d.outside; })[0];
    }
    function chevron(o) {
      var pts = o === "left" ? "16 18.112 9.81111111 12 16 5.87733333 14.0888889 4 6 12 14.0888889 20" : "8 18.112 14.18888889 12 8 5.87733333 9.91111111 4 18 12 9.91111111 20";
      return svg('<svg class="openui-calendar-chevron" width="24" height="24" viewBox="0 0 24 24"><polygon points="' + pts + '"></polygon></svg>');
    }
    function trigger(cls, text) {
      var t = el("button", { type: "button", role: "combobox", "aria-expanded": "false", "aria-autocomplete": "none", dir: "ltr", "data-state": "closed",
        "class": "openui-select-trigger openui-select-trigger-md openui-calendar-select-trigger " + cls }, [
        el("span", { style: "pointer-events: none;" }, [text]), svg(ICON.chevronDown)]);
      return t;
    }
    function build() {
      var mode = current().mode === "range" ? "range" : "single", sel = selection(), today = new Date();
      var M = cal.month;
      var prev = dl.addMonths(M, -1), next = dl.addMonths(M, 1);
      var hasPrev = !(prev < dl.som(NAV_START)), hasNext = !(next > dl.som(NAV_END));
      var root = el("div", { "class": "rdp-root openui-calendar-root", lang: "en-US", "data-mode": mode });
      var months = el("div", { "class": "rdp-months" });
      var nav = el("nav", { "class": "rdp-nav openui-calendar-nav-fullscreen", "aria-label": "Navigation bar" }, [
        el("button", { type: "button", "class": "openui-calendar-button-previous ", tabindex: hasPrev ? null : "-1", "aria-disabled": hasPrev ? null : "true", "aria-label": "Go to the Previous Month" }, [chevron("left")]),
        el("button", { type: "button", "class": "openui-calendar-button-next ", tabindex: hasNext ? null : "-1", "aria-disabled": hasNext ? null : "true", "aria-label": "Go to the Next Month" }, [chevron("right")])]);
      var status = el("span", { role: "status", "aria-live": "polite" }, [dl.caption(M)]);
      var ss = status.style;
      ss.border = "0"; ss.clip = "rect(0 0 0 0)"; ss.height = "1px"; ss.margin = "-1px"; ss.overflow = "hidden"; ss.padding = "0";
      ss.position = "absolute"; ss.width = "1px"; ss.whiteSpace = "nowrap"; ss.wordWrap = "normal";
      var mt = trigger("openui-calendar-months-dropdown", MONTHS[M.getMonth()]);
      var yt = trigger("openui-calendar-years-dropdown", String(M.getFullYear()));
      mt.__fmKind = "months"; yt.__fmKind = "years";
      var caption = el("div", { "class": "openui-calendar-month-caption" }, [
        el("div", { "class": "rdp-dropdowns openui-calendar-dropdowns-fullscreen" }, [mt, yt, status])]);
      var thead = el("thead", { "aria-hidden": "true" }, [el("tr", { "class": "openui-calendar-weekdays" },
        [0, 1, 2, 3, 4, 5, 6].map(function (i) { return el("th", { "aria-label": DAYS[i], "class": "openui-calendar-weekday", scope: "col" }, [DAYS[i].slice(0, 2)]); }))]);
      var tbody = el("tbody", { "class": "rdp-weeks" });
      var ds = days(), ft = focusTarget(ds, sel);
      var isR = mode === "range" && sel.isRange && sel.range;
      var F = isR && sel.range.from && toDate(sel.range.from.raw), T = isR && sel.range.to && toDate(sel.range.to.raw);
      for (var w = 0; w < ds.length; w += 7) {
        var tr = el("tr", { "class": "rdp-week" });
        ds.slice(w, w + 7).forEach(function (day) {
          var m = { focused: !day.hidden && isEqualTo(cal.focused, day), hidden: day.hidden, outside: day.outside, today: dl.sameDay(day.date, today) };
          m.selected = isSelected(sel, day.date);
          var cls = ["openui-calendar-" + mode + "-day"];
          if (m.focused) cls.push("rdp-focused");
          if (m.hidden) cls.push("rdp-hidden");
          if (m.outside) cls.push("rdp-outside");
          if (m.today) cls.push("openui-calendar-today");
          if (m.selected && mode === "single") cls.push("openui-calendar-single-day-selected");
          if (isR) {
            m.rs = !!(F && T && dSame(day.date, F)); m.re = !!(F && T && dSame(day.date, T)); m.rm = rangeIncludes(sel.range, day.date, true);
            if (m.rs) cls.push("openui-calendar-range-start");
            if (m.re) cls.push("openui-calendar-range-end");
            if (m.rm) cls.push("openui-calendar-range-middle");
          }
          var td = el("td", { "class": cls.join(" "), role: "gridcell", "aria-selected": m.selected ? "true" : null, "data-day": dl.iso(day.date),
            "data-month": day.outside ? dl.monthId(day.date) : null, "data-selected": m.selected ? "true" : null, "data-hidden": m.hidden ? "true" : null,
            "data-outside": day.outside ? "true" : null, "data-focused": m.focused ? "true" : null, "data-today": m.today ? "true" : null });
          if (!m.hidden) {
            var label = dl.pppp(day.date);
            if (m.today) label = "Today, " + label;
            if (m.selected) label += ", selected";
            var b = el("button", { "class": "openui-calendar-" + mode + "-day-button", type: "button", tabindex: ft && isEqualTo(ft, day) ? "0" : "-1", "aria-label": label }, [String(day.date.getDate())]);
            b.__fmDay = day;
            td.appendChild(b);
          }
          tr.appendChild(td);
        });
        tbody.appendChild(tr);
      }
      var grid = el("table", { role: "grid", "aria-multiselectable": mode === "range" ? "true" : "false", "aria-label": dl.caption(M), "class": "openui-calendar-month-grid" }, [thead, tbody]);
      grid.__fmMonth = M.getTime();
      months.appendChild(nav);
      months.appendChild(el("div", { "class": "openui-calendar-month" }, [caption, grid]));
      root.appendChild(months);
      return root;
    }
    // Patch the live tree like React would: keep nodes (focus survives), replace remounted ones.
    function patch(old, nu, remount) {
      if (old.nodeType === 3 && nu.nodeType === 3) { if (old.data !== nu.data) old.data = nu.data; return old; }
      if (old.nodeType !== 1 || nu.nodeType !== 1 || old.tagName !== nu.tagName || (remount && nu.__fmKind) ||
        (old.__fmMonth !== undefined && old.__fmMonth !== nu.__fmMonth)) {
        old.parentNode.replaceChild(nu, old);
        return nu;
      }
      if (old.tagName === "svg") return old;
      [].slice.call(old.attributes).forEach(function (a) { if (!nu.hasAttribute(a.name) && a.name !== "aria-hidden" && a.name !== "data-aria-hidden" && a.name !== "aria-controls") old.removeAttribute(a.name); });
      [].forEach.call(nu.attributes, function (a) { if (old.getAttribute(a.name) !== a.value && !(a.name === "data-state" && old.getAttribute("aria-expanded") === "true") && !(a.name === "aria-expanded" && old.getAttribute(a.name) === "true")) old.setAttribute(a.name, a.value); });
      ["__fmDay", "__fmKind", "__fmMonth"].forEach(function (k) { if (nu[k] !== undefined) old[k] = nu[k]; });
      var oc = [].filter.call(old.childNodes, function (n) { return !(n.nodeType === 1 && n.hasAttribute("data-radix-popper-content-wrapper")); });
      var nc = [].slice.call(nu.childNodes);
      for (var i = 0; i < nc.length; i++) {
        if (i < oc.length) patch(oc[i], nc[i], remount);
        else old.insertBefore(nc[i], oc.length ? oc[oc.length - 1].nextSibling : null);
      }
      for (var j = nc.length; j < oc.length; j++) oc[j].remove();
      return old;
    }
    // remount: the Calendar component re-rendered (its dropdown components are new each render).
    var rendering = false;
    function render(remount) {
      if (!portal || !cal || rendering) return;
      rendering = true;
      try { renderNow(remount); } finally { rendering = false; }
    }
    function renderNow(remount) {
      var container = portal.querySelector(".openui-calendar-container");
      var nu = build();
      if (!container.firstElementChild) container.appendChild(nu);
      else patch(container.firstElementChild, nu, remount);
      [].forEach.call(container.querySelectorAll("button[role=combobox]"), wireSelect);
      if (remount) observe();
      // DayButton: a focused day that (re)mounts takes the focus.
      var grid = container.querySelector("table");
      if (grid !== lastGrid) {
        lastGrid = grid;
        var fb = grid && grid.querySelector("td[data-focused] button");
        if (fb && document.activeElement !== fb) fb.focus();
      }
    }
    var lastGrid = null;
    // MonthsDropdown/YearsDropdown measure .rdp-months with a ResizeObserver (debounced 100ms),
    // once their `container` (the Calendar's ref, null on its first render) is known.
    function observe() {
      if (ro) { ro.disconnect(); ro = null; }
      clearTimeout(roTimer);
      st.sizes = null;
      if (st.renders === 0) return;
      var target = portal.querySelector(".openui-calendar-container > * > *");
      if (!target || !window.ResizeObserver) return;
      ro = new ResizeObserver(function (entries) {
        clearTimeout(roTimer);
        roTimer = setTimeout(function () {
          var r = entries[0] && entries[0].contentRect;
          st.sizes = { w: (r && r.width) || 0, h: (r && r.height) || 0 };
        }, 100);
      });
      ro.observe(target);
    }
    function wireSelect(t) {
      if (t.__fmSel) return;
      t.__fmSel = true;
      var years = t.__fmKind === "years";
      selectTrigger(t, function () {
        var M = cal.month, items;
        if (years) {
          items = [];
          for (var y = NAV_START.getFullYear(); y <= NAV_END.getFullYear(); y++) items.push({ v: String(y), l: String(y) });
          return { items: items, value: String(M.getFullYear()) };
        }
        items = MONTHS.map(function (name, i) {
          var m = new Date(M.getFullYear(), i, 1);
          return { v: name, l: name, disabled: m < dl.som(NAV_START) || m > dl.som(NAV_END) };
        });
        return { items: items, value: MONTHS[M.getMonth()] };
      }, function (v) {
        var base = dl.som(cal.month), m;
        if (years) { m = new Date(base.getTime()); m.setFullYear(Number(v)); }
        else { m = new Date(base.getTime()); m.setMonth(MONTHS.indexOf(v)); }
        goToMonth(m);
      }, function () {
        var h = st.sizes ? st.sizes.h : 0, w = st.sizes ? st.sizes.w : 0;
        var o = { container: st.renders > 0 ? portal.querySelector(".openui-calendar-container") : null, sideOffset: 4,
          alignOffset: years ? -75 : 0 };
        if (years) {
          o.contentClass = "openui-select-content openui-calendar-select-content-years";
          o.viewportClass = "openui-select-viewport openui-calendar-select-viewport";
          o.showTick = false; o.itemClass = "openui-calendar-select-item";
          o.style = { minHeight: (h - 45) + "px", maxHeight: (h - 45) + "px" };
        } else {
          o.contentClass = "openui-select-content openui-calendar-select-content-months";
          o.style = { maxHeight: (h - 45) + "px", minWidth: w + "px" };
        }
        return o;
      });
    }
    function goToMonth(d) {
      var m = dl.som(d);
      if (m < dl.som(NAV_START)) m = dl.som(NAV_START);
      if (m > dl.som(NAV_END)) m = dl.som(NAV_END);
      cal.month = m;
      render(false);
    }
    function select(day) {
      var c = current(), sel = selection(), out;
      if (c.mode === "range") {
        var nr = addToRange(day.date, sel.range);
        if (!nr) out = { v: null, keys: [] };
        else {
          var v = {}, keys = [];
          ["from", "to"].forEach(function (k) { if (nr[k]) { v[k] = nr[k].raw; if (nr[k].isDate) keys.push(k); } });
          out = { v: v, keys: keys };
        }
      } else {
        var nd = day.date;
        if (lTruthy(sel.raw) && dSame(nd, toDate(sel.raw))) nd = undefined;
        out = nd ? { v: nd.toISOString(), keys: ["."] } : { v: null, keys: [] };
      }
      st.sel = { mode: c.mode, v: out.v, keys: out.keys, open: true };
      st.renders++;
      render(true);
      send("select", JSON.stringify(out));
    }
    function moveFocus(by, dir) {
      if (!cal.focused) return;
      var d = cal.focused.date, n = dir === "after" ? 1 : -1, f;
      if (by === "day") f = dl.addDays(d, n);
      else if (by === "week") f = dl.addDays(d, 7 * n);
      else if (by === "month") f = dl.addMonths(d, n);
      else if (by === "year") f = dl.addMonths(d, 12 * n);
      else if (by === "startOfWeek") f = dl.sow(d);
      else f = dl.eow(d);
      if (dir === "before" && f < NAV_START) f = new Date(NAV_START.getTime());
      if (dir === "after" && f > NAV_END) f = new Date(NAV_END.getTime());
      var fd = { date: f, dm: f };
      var inCal = days().some(function (x) { return isEqualTo(x, fd); });
      // The old button blurs: in the same month its onBlur closure already sees the new focused
      // day; across months it is unmounted, and React sends it no blur.
      if (inCal) cal.last = fd;
      if (!inCal) cal.month = dl.som(f);
      cal.focused = fd;
      render(false);
      var b = portal.querySelector("td[data-focused] button");
      if (b && document.activeElement !== b) b.focus();
    }
    function wire(p) {
      p.addEventListener("click", function (e) {
        var navb = e.target.closest(".rdp-nav > button");
        if (navb) {
          var isPrev = navb === navb.parentNode.firstElementChild;
          var target = isPrev ? dl.addMonths(cal.month, -1) : dl.addMonths(cal.month, 1);
          if (isPrev ? target < dl.som(NAV_START) : target > dl.som(NAV_END)) return;
          goToMonth(target);
          return;
        }
        var b = e.target.closest("button");
        if (b && b.__fmDay) {
          e.preventDefault(); e.stopPropagation();
          cal.focused = b.__fmDay;
          select(b.__fmDay);
        }
      });
      p.addEventListener("focusin", function (e) {
        if (e.target.__fmDay && !rendering) { cal.focused = e.target.__fmDay; render(false); }
      });
      p.addEventListener("focusout", function (e) {
        if (e.target.__fmDay && cal && !rendering) { cal.last = cal.focused; cal.focused = null; render(false); }
      });
      var KEYS = { ArrowLeft: ["day", "month", "before"], ArrowRight: ["day", "month", "after"], ArrowDown: ["week", "year", "after"], ArrowUp: ["week", "year", "before"],
        PageUp: ["month", "year", "before"], PageDown: ["month", "year", "after"], Home: ["startOfWeek", "startOfWeek", "before"], End: ["endOfWeek", "endOfWeek", "after"] };
      p.addEventListener("keydown", function (e) {
        if (!e.target.__fmDay) return;
        var k = KEYS[e.key];
        if (!k) return;
        e.preventDefault(); e.stopPropagation();
        moveFocus(e.shiftKey ? k[1] : k[0], k[2]);
      });
    }

    if (cfg().open) setOpen(true, false);
  });

  // Exports for the other parts of this file.
  OUI.__fm = { el: el, svg: svg, ICON: ICON, selectOpen: selectOpen, selectTrigger: selectTrigger, position: position,
    keep: keep, busy: busy, hideOthers: hideOthers };
})();

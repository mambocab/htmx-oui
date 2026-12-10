// Content group behaviors (internal/render/c_content*.go): what upstream keeps in React state or
// gets from effects and Radix. CodeBlock copy feedback, Image/ImageBlock load state and
// ImageBlock's container breakpoint, ImageGallery's modal (a portal on document.body upstream),
// Callout auto-dismiss, card-block carousel edge masks, keyboard activation of clickable cards,
// SnippetCard's tooltips shown only when the text is truncated (Radix Tooltip), and TextContent's
// citation popovers.
(function () {
  "use strict";
  var SVG_ATTRS = 'xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"';
  var PATHS = {
    copy: '<rect width="14" height="14" x="8" y="8" rx="2" ry="2"></rect><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"></path>',
    "check-check": '<path d="M18 6 7 17l-5-5"></path><path d="m22 10-7.5 7.5L13 16"></path>',
    x: '<path d="M18 6 6 18"></path><path d="m6 6 12 12"></path>',
    "chevron-left": '<path d="m15 18-6-6 6-6"></path>',
    "chevron-right": '<path d="m9 18 6-6-6-6"></path>',
  };
  function svg(name, size) {
    size = size || 24;
    return '<svg ' + SVG_ATTRS.replace('viewBox', 'width="' + size + '" height="' + size + '" viewBox') + ' class="lucide lucide-' + name + '">' + PATHS[name] + "</svg>";
  }
  function iconButton(variant, size, label, icon, extra) {
    var b = document.createElement("button");
    b.className = "openui-icon-button openui-icon-button-" + variant + " openui-icon-button-" + size + " openui-icon-button-square" + (extra ? " " + extra : "");
    b.setAttribute("aria-label", label);
    b.innerHTML = '<span class="openui-icon-button-icon">' + svg(icon) + "</span>";
    return b;
  }

  // CodeBlock copy button (also inside markdown code fences)
  document.addEventListener("click", function (e) {
    var btn = e.target.closest && e.target.closest(".openui-code-block-copy-button");
    if (!btn) return;
    var wrap = btn.closest(".openui-code-block-wrapper");
    var code = wrap && wrap.querySelector(".openui-code-block-syntax-highlighter");
    var text = code ? (code.querySelector("code") || code).textContent : "";
    try { if (navigator.clipboard) navigator.clipboard.writeText(text).catch(function () {}); } catch (_) {}
    setCopied(btn, true);
    // Like upstream, every click schedules its own reset (earlier timers are not cleared).
    setTimeout(function () { setCopied(btn, false); }, 1000);
  });
  function setCopied(btn, on) {
    btn.classList.toggle("openui-code-block-copy-button-copied", on);
    btn.setAttribute("aria-label", on ? "Copied to clipboard" : "Copy code");
    var span = btn.querySelector(".openui-icon-button-icon");
    if (span) span.innerHTML = svg(on ? "check-check" : "copy");
  }

  // Image (components/Image): openui-image--error after a failed load.
  OUI.behavior("img[data-oui-image]", function (img) {
    if (!img.__ouiImage) {
      img.__ouiImage = true;
      img.addEventListener("load", function () { img.__ouiErr = false; img.classList.remove("openui-image--error"); });
      img.addEventListener("error", function () { img.__ouiErr = true; img.classList.add("openui-image--error"); });
    }
    if (img.complete && img.getAttribute("src") && img.naturalWidth === 0) img.__ouiErr = true;
    if (img.__ouiErr) img.classList.add("openui-image--error");
  });

  // ImageBlock: loader until load/error, error classes, mobile breakpoint (<480px)
  OUI.behavior("[data-oui-image-block]", function (w) {
    var img = w.querySelector("img");
    if (!img) return;
    function apply() {
      var st = w.__ouiState; // undefined (loading), "ok" or "error"
      var loader = w.querySelector(".openui-image-block-loader");
      if (st && loader) loader.remove();
      var err = st === "error";
      w.classList.toggle("openui-image-block-wrapper--error", err);
      img.classList.toggle("openui-image-block-image--error", err);
      // style={undefined} after an error: React clears the declaration it set; a src it could
      // not set (a bad url()) never made a style attribute.
      // A later load sets it again.
      if (err && w.style.getPropertyValue("--bg-image")) w.style.removeProperty("--bg-image");
      else if (!err && w.__ouiBg && !w.style.getPropertyValue("--bg-image")) w.style.setProperty("--bg-image", w.__ouiBg);
      var mobile = w.clientWidth < 480;
      w.classList.toggle("openui-image-block-wrapper--mobile", mobile);
      img.classList.toggle("openui-image-block-image--mobile", mobile);
    }
    if (!w.__ouiImageBlock) {
      w.__ouiImageBlock = true;
      img.addEventListener("load", function () { w.__ouiState = "ok"; apply(); });
      img.addEventListener("error", function () { w.__ouiState = "error"; apply(); });
      if (window.ResizeObserver) new ResizeObserver(function () { requestAnimationFrame(apply); }).observe(w);
    }
    w.__ouiBg = w.style.getPropertyValue("--bg-image"); // as the server rendered it
    if (img.complete) w.__ouiState = img.naturalWidth === 0 ? "error" : "ok";
    apply();
  });

  // Callout: a $visible binding auto-dismisses 3s after each render.
  OUI.behavior("[data-oui-callout]", function (el) {
    clearTimeout(el.__ouiTimer);
    el.__ouiTimer = setTimeout(function () {
      if (!el.isConnected) return;
      // Standalone page: no server to store the binding; unmount the callout as upstream does.
      if (OUI.standalone()) el.remove(); else OUI.send(el, "dismiss");
    }, 3000);
  });

  // Clickable cards: Enter/Space activate (cardKeyDownHandler)
  document.addEventListener("keydown", function (e) {
    if (e.key !== "Enter" && e.key !== " ") return;
    var card = e.target;
    if (!card.hasAttribute || !card.hasAttribute("data-oui-card")) return;
    e.preventDefault();
    OUI.send(card, "activate");
  });

  // Card block carousels: edge masks while scrolled/overflowing (useCarouselMask)
  OUI.behavior("[data-oui-carousel-mask]", function (el) {
    var base = el.getAttribute("data-oui-carousel-mask");
    function update() {
      el.classList.toggle(base + "--mask-left", el.scrollLeft > 0);
      el.classList.toggle(base + "--mask-right", Math.ceil(el.scrollLeft) + el.offsetWidth < el.scrollWidth);
    }
    if (!el.__ouiMask) {
      el.__ouiMask = true;
      if (window.ResizeObserver) new ResizeObserver(update).observe(el);
      new MutationObserver(update).observe(el, { childList: true, subtree: true });
      el.addEventListener("scroll", update, { passive: true });
    }
    update();
  });

  // TooltipWrapper(showOnlyWhenTruncated) on snippet cards (Radix Tooltip: delay 100ms,
  // side bottom, align start, sideOffset 5, hoverable content with a pointer grace area)
  var tipSeq = 0;
  OUI.behavior("[data-oui-tip]", function (el) {
    function truncated(sel) {
      var t = el.querySelector(sel);
      return !!t && (t.scrollWidth > t.clientWidth || t.scrollHeight > t.clientHeight);
    }
    function measure() {
      var h = el.getAttribute("data-oui-tip-heading"), c = el.getAttribute("data-oui-tip-content");
      el.__ouiTip = {
        heading: truncated(".openui-text-block__primary") ? h : null,
        content: truncated(".openui-text-block__secondary") ? c : null,
      };
      var on = !!(el.__ouiTip.heading || el.__ouiTip.content);
      if (!on) { hideTip(el); clearTrigger(el); return; }
      if (el.__ouiTipOpen) setOpenAttrs(el); else el.setAttribute("data-state", "closed");
    }
    if (!el.__ouiTipBound) {
      el.__ouiTipBound = true;
      if (window.ResizeObserver) new ResizeObserver(measure).observe(el);
      el.addEventListener("pointermove", function (e) {
        if (e.pointerType === "touch" || !el.getAttribute("data-state") || el.__ouiTipOpen || el.__ouiTipTimer) return;
        el.__ouiTipTimer = setTimeout(function () { el.__ouiTipTimer = null; showTip(el); }, 100);
      });
      el.addEventListener("pointerleave", function (e) {
        clearTimeout(el.__ouiTipTimer); el.__ouiTipTimer = null;
        if (el.__ouiTipOpen) graceArea(el, e);
      });
      el.addEventListener("pointerdown", function () { clearTimeout(el.__ouiTipTimer); el.__ouiTipTimer = null; hideTip(el); });
    }
    measure();
  });
  function clearTrigger(el) {
    ["data-state", "aria-describedby", "data-radix-popper-side", "data-radix-popper-align"].forEach(function (a) { el.removeAttribute(a); });
  }
  function setOpenAttrs(el) {
    el.setAttribute("data-state", "delayed-open");
    el.setAttribute("aria-describedby", el.__ouiTipOpen.__ouiId);
    el.setAttribute("data-radix-popper-side", "bottom");
    el.setAttribute("data-radix-popper-align", "start");
  }
  function showTip(el) {
    var tip = el.__ouiTip;
    if (!tip || !(tip.heading || tip.content) || el.__ouiTipOpen) return;
    var id = "oui-tip-" + (++tipSeq);
    var wrap = document.createElement("div");
    wrap.setAttribute("data-radix-popper-content-wrapper", "");
    var content = document.createElement("div");
    content.className = "openui-tooltip-content";
    content.id = id;
    content.setAttribute("role", "tooltip");
    content.setAttribute("data-side", "bottom");
    content.setAttribute("data-align", "start");
    content.setAttribute("data-state", "delayed-open");
    content.style.cssText = "--radix-tooltip-content-transform-origin: var(--radix-popper-transform-origin); --radix-tooltip-content-available-width: var(--radix-popper-available-width); --radix-tooltip-content-available-height: var(--radix-popper-available-height); --radix-tooltip-trigger-width: var(--radix-popper-anchor-width); --radix-tooltip-trigger-height: var(--radix-popper-anchor-height);";
    var body = document.createElement("div");
    body.className = "openui-tooltip-body";
    if (tip.heading) { var s = document.createElement("span"); s.className = "openui-tooltip-heading"; s.textContent = tip.heading; body.appendChild(s); }
    if (tip.content) { var t = document.createElement("span"); t.className = "openui-tooltip-text-content"; t.textContent = tip.content; body.appendChild(t); }
    content.appendChild(body);
    wrap.appendChild(content);
    document.body.appendChild(wrap);
    wrap.__ouiId = id;
    el.__ouiTipOpen = wrap;
    placeTip(el);
    setOpenAttrs(el);
  }
  function placeTip(el) {
    var wrap = el.__ouiTipOpen, r = el.getBoundingClientRect();
    var vw = document.documentElement.clientWidth, vh = document.documentElement.clientHeight;
    var dpr = window.devicePixelRatio || 1, round = function (v) { return Math.round(v * dpr) / dpr; };
    var z = getComputedStyle(wrap.firstChild).zIndex;
    wrap.style.cssText = "position: fixed; left: 0px; top: 0px; transform: translate(" + round(r.left) + "px, " + round(r.bottom + 5) + "px); min-width: max-content;" +
      " --radix-popper-transform-origin: 0% 0px; --radix-popper-available-width: " + vw + "px; --radix-popper-available-height: " + (vh - r.bottom - 5) + "px;" +
      " --radix-popper-anchor-width: " + r.width + "px; --radix-popper-anchor-height: " + r.height + "px;" + (z && z !== "auto" ? " z-index: " + z + ";" : "");
  }
  function hideTip(el) {
    if (el.__ouiGrace) { document.removeEventListener("pointermove", el.__ouiGrace); el.__ouiGrace = null; }
    if (!el.__ouiTipOpen) return;
    el.__ouiTipOpen.remove();
    el.__ouiTipOpen = null;
    el.removeAttribute("aria-describedby");
    el.removeAttribute("data-radix-popper-side");
    el.removeAttribute("data-radix-popper-align");
    if (el.hasAttribute("data-state")) el.setAttribute("data-state", "closed");
  }
  // Radix TooltipContentHoverable: after the pointer leaves the trigger, keep the tooltip open while
  // it stays in the hull of the exit point and the content, or enters the trigger or content.
  function graceArea(el, e) {
    var r = el.getBoundingClientRect(), p = { x: e.clientX, y: e.clientY };
    var d = { top: Math.abs(r.top - p.y), bottom: Math.abs(r.bottom - p.y), right: Math.abs(r.right - p.x), left: Math.abs(r.left - p.x) };
    var m = Math.min(d.top, d.bottom, d.right, d.left), side = m === d.left ? "left" : m === d.right ? "right" : m === d.top ? "top" : "bottom";
    var pad = 5, pts;
    if (side === "top") pts = [{ x: p.x - pad, y: p.y + pad }, { x: p.x + pad, y: p.y + pad }];
    else if (side === "bottom") pts = [{ x: p.x - pad, y: p.y - pad }, { x: p.x + pad, y: p.y - pad }];
    else if (side === "left") pts = [{ x: p.x + pad, y: p.y - pad }, { x: p.x + pad, y: p.y + pad }];
    else pts = [{ x: p.x - pad, y: p.y - pad }, { x: p.x - pad, y: p.y + pad }];
    var c = el.__ouiTipOpen.firstChild.getBoundingClientRect();
    pts.push({ x: c.left, y: c.top }, { x: c.right, y: c.top }, { x: c.right, y: c.bottom }, { x: c.left, y: c.bottom });
    var hull = convexHull(pts);
    if (el.__ouiGrace) document.removeEventListener("pointermove", el.__ouiGrace);
    el.__ouiGrace = function (ev) {
      var content = el.__ouiTipOpen && el.__ouiTipOpen.firstChild;
      if (el.contains(ev.target) || (content && content.contains(ev.target))) {
        document.removeEventListener("pointermove", el.__ouiGrace); el.__ouiGrace = null; return;
      }
      if (!inPolygon({ x: ev.clientX, y: ev.clientY }, hull)) hideTip(el);
    };
    // Radix installs the listener from an effect, i.e. after the current pointer event.
    var fn = el.__ouiGrace;
    setTimeout(function () { if (el.__ouiGrace === fn) document.addEventListener("pointermove", fn); }, 0);
    var content = el.__ouiTipOpen.firstChild;
    if (!content.__ouiTipContent) {
      content.__ouiTipContent = true;
      content.addEventListener("pointerleave", function (ev) { if (el.__ouiTipOpen) graceFromContent(el, ev); });
    }
  }
  function graceFromContent(el, e) {
    // Leaving the content back toward the trigger: hull of the exit point and the trigger.
    var r = el.getBoundingClientRect(), p = { x: e.clientX, y: e.clientY };
    var hull = convexHull([{ x: p.x - 5, y: p.y - 5 }, { x: p.x + 5, y: p.y - 5 }, { x: p.x - 5, y: p.y + 5 }, { x: p.x + 5, y: p.y + 5 },
      { x: r.left, y: r.top }, { x: r.right, y: r.top }, { x: r.right, y: r.bottom }, { x: r.left, y: r.bottom }]);
    if (el.__ouiGrace) document.removeEventListener("pointermove", el.__ouiGrace);
    el.__ouiGrace = function (ev) {
      var content = el.__ouiTipOpen && el.__ouiTipOpen.firstChild;
      if (el.contains(ev.target) || (content && content.contains(ev.target))) {
        document.removeEventListener("pointermove", el.__ouiGrace); el.__ouiGrace = null; return;
      }
      if (!inPolygon({ x: ev.clientX, y: ev.clientY }, hull)) hideTip(el);
    };
    var fn = el.__ouiGrace;
    setTimeout(function () { if (el.__ouiGrace === fn) document.addEventListener("pointermove", fn); }, 0);
  }
  function inPolygon(pt, poly) {
    var inside = false;
    for (var i = 0, j = poly.length - 1; i < poly.length; j = i++) {
      var xi = poly[i].x, yi = poly[i].y, xj = poly[j].x, yj = poly[j].y;
      if (((yi > pt.y) !== (yj > pt.y)) && (pt.x < (xj - xi) * (pt.y - yi) / (yj - yi) + xi)) inside = !inside;
    }
    return inside;
  }
  function convexHull(points) {
    var ps = points.slice().sort(function (a, b) { return a.x - b.x || a.y - b.y; });
    if (ps.length <= 1) return ps;
    var cross = function (o, a, b) { return (a.x - o.x) * (b.y - o.y) - (a.y - o.y) * (b.x - o.x); };
    var lower = [], upper = [], i;
    for (i = 0; i < ps.length; i++) { while (lower.length >= 2 && cross(lower[lower.length - 2], lower[lower.length - 1], ps[i]) <= 0) lower.pop(); lower.push(ps[i]); }
    for (i = ps.length - 1; i >= 0; i--) { while (upper.length >= 2 && cross(upper[upper.length - 2], upper[upper.length - 1], ps[i]) <= 0) upper.pop(); upper.push(ps[i]); }
    lower.pop(); upper.pop();
    return lower.concat(upper);
  }

  // Inline [n] citations in TextContent (Citation: Radix Tooltip driven by usePinnableTooltip).
  // The leaf's button carries data-oui-citation: [{index, title, sourceName, url?}]. Hover opens
  // at once; leaving the trigger or tooltip closes after 200ms unless pinned; clicking the trigger
  // toggles the pin; clicking the tooltip (or an item, which opens its url) closes it; a pointer
  // down outside any citation button closes it; one open at a time. Radix's own open/delay state
  // only shows as the data-state ("instant-open" vs "delayed-open", after 700ms of hover).
  var openCitations = [];
  OUI.behavior("button.openui-citation[data-oui-citation]", function (b) {
    openCitations.slice().forEach(function (s) { if (!s.btn.isConnected) citSetOpen(s, false); });
    var s = b.__ouiCit;
    if (s) { if (s.open) citTriggerAttrs(s); else b.setAttribute("data-state", "closed"); return; }
    try { s = { sources: JSON.parse(b.getAttribute("data-oui-citation")) || [] }; } catch (_) { return; }
    b.__ouiCit = s;
    s.btn = b; s.open = false; s.pinned = false; s.leave = null; s.state = "closed";
    s.wasDelayed = false; s.openTimer = 0; s.provDelayed = true; s.skipTimer = 0; s.hasPM = false; s.ptrDown = false;
    b.addEventListener("mouseenter", function () { citMouseEnter(s); });
    b.addEventListener("mouseleave", function () { citMouseLeave(s); });
    b.addEventListener("pointermove", function (e) {
      if (e.pointerType === "touch" || s.hasPM) return;
      if (s.provDelayed) citRadixDelayedOpen(s); else citRadixOpen(s);
      s.hasPM = true;
    });
    b.addEventListener("pointerleave", function () { clearTimeout(s.openTimer); s.openTimer = 0; s.hasPM = false; });
    b.addEventListener("pointerdown", function () {
      if (s.open) citRadixClose(s);
      s.ptrDown = true;
      document.addEventListener("pointerup", function () { s.ptrDown = false; }, { once: true });
    });
    b.addEventListener("focus", function () { if (!s.ptrDown) citRadixOpen(s); });
    b.addEventListener("blur", function () { citRadixClose(s); });
    b.addEventListener("click", function () {
      var was = s.open;
      clearTimeout(s.leave); s.leave = null;
      s.pinned = !s.pinned;
      citSetOpen(s, s.pinned);
      clearTimeout(s.openTimer); s.openTimer = 0;
      if (was) citProvClose(s); // Radix onClose against the open state it last rendered
    });
  });
  // usePinnableTooltip
  function citMouseEnter(s) {
    clearTimeout(s.leave); s.leave = null;
    if (!s.pinned) citSetOpen(s, true);
  }
  function citMouseLeave(s) {
    if (s.pinned) return;
    s.leave = setTimeout(function () { s.leave = null; citSetOpen(s, false); }, 200);
  }
  function citCloseTooltip(s) {
    clearTimeout(s.leave); s.leave = null;
    s.pinned = false;
    citSetOpen(s, false);
  }
  // Radix Tooltip internals (open is controlled, so these only feed its provider's delay state).
  function citRadixOpen(s) { clearTimeout(s.openTimer); s.openTimer = 0; s.wasDelayed = false; if (!s.open) citProvOpen(s); }
  function citRadixClose(s) { clearTimeout(s.openTimer); s.openTimer = 0; if (s.open) citProvClose(s); }
  function citRadixDelayedOpen(s) {
    clearTimeout(s.openTimer);
    s.openTimer = setTimeout(function () { s.openTimer = 0; s.wasDelayed = true; if (!s.open) citProvOpen(s); }, 700);
  }
  function citProvOpen(s) {
    clearTimeout(s.skipTimer); s.provDelayed = false;
    openCitations.forEach(function (o) { if (o !== s) citRadixClose(o); }); // TOOLTIP_OPEN
  }
  function citProvClose(s) {
    clearTimeout(s.skipTimer);
    s.skipTimer = setTimeout(function () { s.provDelayed = true; }, 300);
  }
  function citTriggerAttrs(s) {
    s.btn.setAttribute("data-state", s.state);
    s.btn.setAttribute("aria-describedby", s.id);
    s.btn.setAttribute("data-radix-popper-side", s.side);
    s.btn.setAttribute("data-radix-popper-align", "start");
  }
  function citSetOpen(s, open) {
    if (open === s.open) return;
    s.open = open;
    var b = s.btn;
    if (!open) {
      openCitations = openCitations.filter(function (o) { return o !== s; });
      if (s.wrap) s.wrap.remove();
      s.wrap = null;
      if (s.down) { document.removeEventListener("pointerdown", s.down); s.down = null; }
      s.state = "closed";
      b.setAttribute("data-state", "closed");
      b.removeAttribute("aria-describedby");
      b.removeAttribute("data-radix-popper-side");
      b.removeAttribute("data-radix-popper-align");
      return;
    }
    s.state = s.wasDelayed ? "delayed-open" : "instant-open";
    s.id = "oui-tip-" + (++tipSeq);
    s.side = "bottom";
    var wrap = document.createElement("div");
    wrap.setAttribute("data-radix-popper-content-wrapper", "");
    var content = document.createElement("div");
    content.setAttribute("data-side", "bottom");
    content.setAttribute("data-align", "start");
    content.setAttribute("data-state", s.state);
    content.setAttribute("role", "tooltip");
    content.id = s.id;
    content.className = "openui-citation-tooltip";
    content.style.cssText = "--radix-tooltip-content-transform-origin: var(--radix-popper-transform-origin); --radix-tooltip-content-available-width: var(--radix-popper-available-width); --radix-tooltip-content-available-height: var(--radix-popper-available-height); --radix-tooltip-trigger-width: var(--radix-popper-anchor-width); --radix-tooltip-trigger-height: var(--radix-popper-anchor-height);";
    var list = document.createElement("div");
    list.className = "openui-citation-tooltip__content";
    s.sources.forEach(function (src) { list.appendChild(citItem(s, src)); });
    content.appendChild(list);
    content.addEventListener("mouseenter", function () { citMouseEnter(s); });
    content.addEventListener("mouseleave", function () { citMouseLeave(s); });
    content.addEventListener("click", function () { citCloseTooltip(s); });
    wrap.appendChild(content);
    document.body.appendChild(wrap);
    s.wrap = wrap;
    citPlace(s);
    citTriggerAttrs(s);
    // DismissableLayer: pointer down outside the content (installed after the current event).
    var down = function (e) {
      if (content.contains(e.target)) return;
      if (e.target.closest && e.target.closest(".openui-citation")) { citRadixClose(s); return; }
      citCloseTooltip(s);
      citRadixClose(s);
    };
    setTimeout(function () { if (s.wrap === wrap) { s.down = down; document.addEventListener("pointerdown", down); } }, 0);
    // usePinnableTooltip's group event: other open citations close.
    openCitations.slice().forEach(function (o) { citCloseTooltip(o); });
    openCitations.push(s);
  }
  function citItem(s, src) {
    var hasUrl = typeof src.url === "string" && src.url.trim() !== "";
    var it = document.createElement("button");
    it.className = "openui-citation-item" + (hasUrl ? " openui-citation-item--has-url" : "");
    it.type = "button";
    var logo = document.createElement("div");
    logo.className = "openui-citation-item__logo";
    var fav = citFavicon(src.url);
    var globe = function () { logo.innerHTML = '<svg ' + SVG_ATTRS.replace("viewBox", 'width="24" height="24" viewBox') + ' class="lucide lucide-globe"><circle cx="12" cy="12" r="10"></circle><path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20"></path><path d="M2 12h20"></path></svg>'; };
    if (fav) {
      var img = document.createElement("img");
      if (src.sourceName != null) img.setAttribute("alt", src.sourceName);
      img.setAttribute("height", "24");
      img.setAttribute("width", "24");
      img.className = "openui-source-favicon-image";
      img.addEventListener("load", function () { if (img.naturalWidth <= 16 && img.naturalHeight <= 16) globe(); });
      img.addEventListener("error", globe);
      img.setAttribute("src", fav);
      logo.appendChild(img);
    } else globe();
    var body = document.createElement("div");
    body.className = "openui-citation-item__content";
    var t = document.createElement("div");
    t.className = "openui-citation-item__title";
    t.textContent = src.title;
    var n = document.createElement("div");
    n.className = "openui-citation-item__source";
    n.textContent = src.sourceName;
    body.appendChild(t); body.appendChild(n);
    it.appendChild(logo); it.appendChild(body);
    it.addEventListener("click", function () {
      var u = typeof src.url === "string" ? src.url.trim() : "";
      if (u && !/^\s*(?:javascript|data|vbscript|file)\s*:/i.test(u.replace(/[\u0000-\u001F\u007F]/g, ""))) window.open(u, "_blank", "noopener,noreferrer");
      citCloseTooltip(s);
    });
    return it;
  }
  function citFavicon(url) { // getFaviconUrl
    if (!url) return "";
    try { return "https://www.google.com/s2/favicons?sz=128&domain=" + new URL(url).hostname; } catch (_) { return ""; }
  }
  // Popper: side bottom (flips to top when it doesn't fit), align start, sideOffset 4, alignOffset -8,
  // shifted into the viewport.
  function citPlace(s) {
    var wrap = s.wrap, content = wrap.firstChild, r = s.btn.getBoundingClientRect();
    var vw = document.documentElement.clientWidth, vh = document.documentElement.clientHeight;
    var dpr = window.devicePixelRatio || 1, round = function (v) { return Math.round(v * dpr) / dpr; };
    wrap.style.cssText = "position: fixed; left: 0px; top: 0px; min-width: max-content;";
    var c = content.getBoundingClientRect();
    var side = "bottom", y = r.bottom + 4, avail = vh - r.bottom - 4;
    if (y + c.height > vh && r.top - 4 - c.height >= 0) { side = "top"; y = r.top - 4 - c.height; avail = r.top - 4; }
    var x = Math.max(0, Math.min(r.left - 8, vw - c.width));
    s.side = side;
    content.setAttribute("data-side", side);
    var z = getComputedStyle(content).zIndex;
    wrap.style.cssText = "position: fixed; left: 0px; top: 0px; transform: translate(" + round(x) + "px, " + round(y) + "px); min-width: max-content;" +
      " --radix-popper-transform-origin: 0% " + (side === "top" ? c.height + "px" : "0px") + ";" + (z && z !== "auto" ? " z-index: " + z + ";" : "") +
      " --radix-popper-available-width: " + vw + "px; --radix-popper-available-height: " + avail + "px;" +
      " --radix-popper-anchor-width: " + r.width + "px; --radix-popper-anchor-height: " + r.height + "px;";
  }

  // ImageGallery: grid clicks / Show All open GalleryModal on document.body.
  OUI.behavior("[data-oui-gallery]", function (g) {
    if (g.__ouiGallery) return;
    g.__ouiGallery = true;
    g.__ouiSel = 0;
    g.addEventListener("click", function (e) {
      var cell = e.target.closest(".openui-gallery__image");
      if (cell && g.contains(cell)) {
        var cells = g.querySelectorAll(".openui-gallery__image");
        g.__ouiSel = Array.prototype.indexOf.call(cells, cell);
        openGallery(g);
        return;
      }
      if (e.target.closest(".openui-gallery__show-all-button button")) {
        if (g.__ouiModal) closeGallery(g); else openGallery(g);
      }
    });
  });
  function galleryImages(g) {
    try { return JSON.parse(g.getAttribute("data-oui-gallery")) || []; } catch (_) { return []; }
  }
  function openGallery(g) {
    if (g.__ouiModal) { renderGallery(g); return; }
    var images = galleryImages(g);
    var modal = document.createElement("div");
    modal.className = "openui-gallery__modal";
    modal.innerHTML =
      '<div class="openui-gallery__modal-content" role="dialog" aria-modal="true" aria-labelledby="openui-gallery-modal-heading">' +
      '<div class="openui-gallery__modal-header"><span id="openui-gallery-modal-heading" class="openui-gallery__modal-heading">All Photos</span></div>' +
      '<div class="openui-gallery__modal-main"><img></div>' +
      '<div class="openui-gallery__modal-carousel-container"><div class="openui-gallery__modal-carousel"></div></div></div>';
    var close = iconButton("secondary", "small", "Close gallery", "x");
    close.addEventListener("click", function () { closeGallery(g); });
    modal.querySelector(".openui-gallery__modal-header").appendChild(close);
    var car = modal.querySelector(".openui-gallery__modal-carousel");
    images.forEach(function (im, i) {
      var th = document.createElement("div");
      th.className = "openui-gallery__modal-thumbnail";
      th.setAttribute("role", "button");
      th.tabIndex = 0;
      th.setAttribute("aria-label", (im && im.alt) || "Gallery image " + (i + 1));
      var img = document.createElement("img");
      if (im && im.src) img.setAttribute("src", im.src);
      img.setAttribute("alt", "");
      img.setAttribute("aria-hidden", "true");
      th.appendChild(img);
      th.addEventListener("click", function () { g.__ouiSel = i; renderGallery(g); });
      th.addEventListener("keydown", function (e) {
        if (e.key === "Enter" || e.key === " ") { e.preventDefault(); g.__ouiSel = i; renderGallery(g); }
      });
      car.appendChild(th);
    });
    var content = modal.querySelector(".openui-gallery__modal-content");
    g.__ouiKey = function (e) { if (e.key === "Escape") closeGallery(g); };
    g.__ouiDown = function (e) { if (!content.contains(e.target)) closeGallery(g); };
    document.addEventListener("keydown", g.__ouiKey);
    document.addEventListener("mousedown", g.__ouiDown);
    document.body.style.overflow = "hidden";
    document.body.appendChild(modal);
    g.__ouiModal = modal;
    g.__ouiCheck = function () { galleryScrollButtons(g); };
    car.addEventListener("scroll", g.__ouiCheck);
    if (window.ResizeObserver) { g.__ouiRO = new ResizeObserver(g.__ouiCheck); g.__ouiRO.observe(car); }
    renderGallery(g);
    galleryScrollButtons(g);
    openGalleries.add(g);
    if (!galleryMO) {
      // The modal is a portal of the gallery: it goes when the gallery leaves the page, or a
      // morph turns the gallery's node into something else. idiomorph may move a node (remove,
      // then insert), so check after the mutation settles.
      galleryMO = new MutationObserver(function () {
        queueMicrotask(function () {
          openGalleries.forEach(function (x) { if (!x.isConnected || !x.hasAttribute("data-oui-gallery")) closeGallery(x); });
        });
      });
      galleryMO.observe(document.documentElement, { childList: true, subtree: true });
    }
  }
  var openGalleries = new Set(), galleryMO = null;
  function renderGallery(g) {
    var m = g.__ouiModal;
    if (!m) return;
    var images = galleryImages(g), i = g.__ouiSel, im = images[i] || {};
    var main = m.querySelector(".openui-gallery__modal-main img");
    if (im.src) main.setAttribute("src", im.src); else main.removeAttribute("src");
    main.setAttribute("alt", im.alt || "Gallery image " + (i + 1));
    var ths = m.querySelectorAll(".openui-gallery__modal-thumbnail");
    for (var k = 0; k < ths.length; k++) {
      ths[k].classList.toggle("openui-gallery__modal-thumbnail--active", k === i);
      ths[k].setAttribute("aria-pressed", k === i ? "true" : "false");
    }
  }
  function galleryScrollButtons(g) {
    var m = g.__ouiModal;
    if (!m) return;
    var car = m.querySelector(".openui-gallery__modal-carousel");
    var cont = m.querySelector(".openui-gallery__modal-carousel-container");
    var want = { left: car.scrollLeft > 0, right: car.scrollLeft + car.offsetWidth < car.scrollWidth };
    ["left", "right"].forEach(function (side) {
      var cls = "openui-gallery__modal-carousel-button-container-" + side;
      var have = cont.querySelector("." + cls);
      if (want[side] && !have) {
        var box = document.createElement("div");
        box.className = "openui-gallery__modal-carousel-button-container " + cls;
        var b = iconButton("secondary", "extra-small", "Scroll images " + side, "chevron-" + side,
          "openui-gallery__carousel-button openui-gallery__carousel-button--" + side);
        b.addEventListener("click", function () {
          var amount = car.getBoundingClientRect().width * 0.28;
          car.scrollBy({ left: side === "left" ? -amount : amount, behavior: "smooth" });
        });
        box.appendChild(b);
        if (side === "left") cont.insertBefore(box, car); else cont.appendChild(box);
      } else if (!want[side] && have) {
        have.remove();
      }
    });
  }
  function closeGallery(g) {
    var m = g.__ouiModal;
    if (!m) return;
    document.removeEventListener("keydown", g.__ouiKey);
    document.removeEventListener("mousedown", g.__ouiDown);
    if (g.__ouiRO) g.__ouiRO.disconnect();
    document.body.style.overflow = "auto";
    m.remove();
    g.__ouiModal = null;
    openGalleries.delete(g);
    if (!openGalleries.size && galleryMO) { galleryMO.disconnect(); galleryMO = null; }
  }
})();

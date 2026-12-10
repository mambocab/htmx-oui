// Layout group: client behavior of components/Tabs, Accordion, SectionBlock (Radix Tabs,
// Accordion, Collapsible, RovingFocusGroup), Carousel, Sources (ListedSources,
// SourceFaviconImage) and Modal (portal, focus, Escape).
//
// Selected tab and open items are rendered by the server from UI state reported here
// (OUI.send(root, "ui", null, {key: value})). What upstream measures after mount (tab indicator,
// collapsible content size, carousel overflow) is computed here and kept across morphs by the
// OUI.preserve hook, driven by data-oui-keep on the server markup:
//   tabindex | style | class   copy that attribute from the live node
//   js                         keep child elements this script inserted
//   favicon                    keep a favicon that fell back to the globe icon
(function () {
  "use strict";

  function root() { return document.getElementById("root"); }

  // Coalesce UI reports per element within a task (Radix may call onValueChange twice for one
  // gesture, e.g. mousedown + the focus it causes).
  function report(el, data) {
    var p = el.__ouiPending;
    if (!p) {
      p = el.__ouiPending = {};
      setTimeout(function () {
        el.__ouiPending = null;
        // Mount the new pane from its template now (docs/adr/0011); the live server then
        // renders the mount and the morph keeps these nodes. Without a template (nested, too
        // big) the switch waits for the server, as before.
        if (el.__ouiLocal) el.__ouiLocal(p);
        if (!OUI.standalone()) OUI.send(el, "ui", null, p);
      }, 0);
    }
    for (var k in data) p[k] = data[k];
  }

  function own(el, rootEl, sel) { return el.closest(sel) === rootEl; }

  // Radix Collapsible content: measure like CollapsibleContentImpl's layout effect.

  function setVar(el, name, v) {
    if (v) el.style.setProperty(name, v + "px"); else el.style.removeProperty(name);
  }
  // fresh: the content's subtree mounts in this same commit. Radix measures in a layout
  // effect, before nested components' effects run: nested Tabs have no active tab yet and
  // nested SectionBlocks have no open section, so measure them that way.
  function measure(el, fresh) {
    var st = el.__ouiColl;
    el.style.transitionDuration = "0s";
    el.style.animationName = "none";
    var undo = [];
    if (fresh) {
      el.querySelectorAll("[data-oui-tabs] > [role=tabpanel]:not([hidden])").forEach(function (p) {
        p.hidden = true;
        undo.push(function () { p.hidden = false; });
      });
      el.querySelectorAll(".openui-foldable-section-content[data-state=open]").forEach(function (p) {
        p.setAttribute("data-state", "closed");
        undo.push(function () { p.setAttribute("data-state", "open"); });
      });
    }
    var r = el.getBoundingClientRect();
    undo.forEach(function (f) { f(); });
    setVar(el, "--radix-collapsible-content-height", r.height);
    setVar(el, "--radix-collapsible-content-width", r.width);
    if (!st.prevented) {
      el.style.transitionDuration = st.orig.t;
      el.style.animationName = st.orig.a;
    }
  }
  function initCollapsible(el) {
    if (el.__ouiColl) return;
    var open = el.getAttribute("data-state") === "open";
    el.__ouiColl = { prevented: open && el.hasAttribute("data-oui-mount-prevent"),
      orig: { t: el.style.transitionDuration, a: el.style.animationName } };
    measure(el, true);
    requestAnimationFrame(function () { el.__ouiColl.prevented = false; });
  }
  // Presence: keep the closing content mounted until its exit animation ends.
  function startExit(el) {
    var name = getComputedStyle(el).animationName;
    if (!name || name === "none") { finishExit(el); return; }
    el.__ouiExiting = true;
    var done = function (e) {
      if (e && e.target !== el) return;
      el.removeEventListener("animationend", done);
      clearTimeout(t);
      if (el.__ouiExiting) finishExit(el);
    };
    var t = setTimeout(done, 1000);
    el.addEventListener("animationend", done);
  }
  function finishExit(el) {
    el.__ouiExiting = false;
    measure(el);
    el.hidden = true;
    while (el.firstChild) el.removeChild(el.firstChild);
  }
  function syncAttrs(from, to, skip) {
    var i, a;
    for (i = 0; i < from.attributes.length; i++) {
      a = from.attributes[i];
      if (skip.indexOf(a.name) < 0 && to.getAttribute(a.name) !== a.value) to.setAttribute(a.name, a.value);
    }
    for (i = to.attributes.length - 1; i >= 0; i--) {
      a = to.attributes[i];
      if (skip.indexOf(a.name) < 0 && !from.hasAttribute(a.name)) to.removeAttribute(a.name);
    }
  }
  function preserveCollapsible(oldNode, newNode) {
    var nowOpen = newNode.getAttribute("data-state") === "open";
    if (oldNode.__ouiExiting) {
      if (!nowOpen) { syncAttrs(newNode, oldNode, ["hidden", "style"]); return false; }
      oldNode.__ouiExiting = false;
    }
    var wasOpen = oldNode.getAttribute("data-state") === "open" && !oldNode.hidden;
    if (!oldNode.__ouiColl) return true;
    if (wasOpen && !nowOpen) {
      syncAttrs(newNode, oldNode, ["hidden", "style"]);
      // The closing content renders its new children until the exit ends, and Radix measures
      // them. The server sends them as the pane's template, which arrives after #root: take
      // it once the morph is done.
      var pk = newNode.getAttribute("data-oui-pane");
      Promise.resolve().then(function () {
        var kid = pk && OUI.pane(pk);
        if (kid) {
          var n = oldNode.cloneNode(false);
          n.appendChild(kid);
          OUI.morph(oldNode, n);
        }
        measure(oldNode);
        startExit(oldNode);
      });
      return false;
    }
    newNode.setAttribute("style", oldNode.getAttribute("style") || "");
    if (!wasOpen && nowOpen) Promise.resolve().then(function () { measure(oldNode, true); });
    return true;
  }

  var prevPreserve = OUI.preserve;
  OUI.preserve = function (oldNode, newNode) {
    if (prevPreserve && prevPreserve(oldNode, newNode) === false) return false;
    if (oldNode.nodeType !== 1 || newNode.nodeType !== 1) return true;
    if (oldNode.hasAttribute("data-oui-collapsible") && newNode.hasAttribute("data-oui-collapsible")) {
      return preserveCollapsible(oldNode, newNode);
    }
    var keep = oldNode.getAttribute("data-oui-keep");
    if (!keep || newNode.getAttribute("data-oui-keep") !== keep) return true;
    var toks = keep.split(" ");
    for (var i = 0; i < toks.length; i++) {
      var t = toks[i];
      if (t === "js") {
        var kids = oldNode.children;
        for (var j = 0; j < kids.length; j++) {
          if (kids[j].__ouiJs) newNode.insertBefore(kids[j].cloneNode(true), newNode.children[j] || null);
        }
      } else if (t === "favicon") {
        var img = newNode.querySelector("img");
        if (oldNode.__ouiFallback && img && img.getAttribute("src") === oldNode.__ouiFallback) return false;
      } else if (oldNode.hasAttribute(t)) {
        newNode.setAttribute(t, oldNode.getAttribute(t));
      } else {
        newNode.removeAttribute(t);
      }
    }
    return true;
  };

  function jsEl(html) {
    var d = document.createElement("div");
    d.innerHTML = html;
    var el = d.firstElementChild;
    el.__ouiJs = true;
    return el;
  }

  // Tabs (Radix Tabs + RovingFocusGroup, components/Tabs TabsList)

  OUI.behavior("[data-oui-tabs]", function (tabs) {
    if (tabs.__ouiTabs) return;
    tabs.__ouiTabs = true;
    var container = tabs.querySelector(":scope > .openui-tabs-list-container");
    var list = container.querySelector(":scope > [role=tablist]");
    var indicator = container.querySelector(":scope > .openui-tabs-indicator");
    var key = tabs.getAttribute("data-oui-key"), ikey = tabs.getAttribute("data-oui-key-interacted");
    var clickFocus = false;
    function triggers() { return Array.prototype.slice.call(list.querySelectorAll(":scope > [role=tab]")); }
    function select(trigger) {
      // Radix's controlled state only calls onValueChange when the value changes.
      if (trigger.getAttribute("data-state") === "active" && !tabs.__ouiPending) return;
      var d = {};
      d[key] = trigger.getAttribute("data-oui-value");
      d[ikey] = "1";
      report(tabs, d);
    }
    // Standalone page: render the new selection here, as the server would (layout2.go layTabs).
    tabs.__ouiLocal = function (d) {
      var v = d[key];
      if (v == null) return;
      var panels = Array.prototype.filter.call(tabs.children, function (x) { return x.getAttribute("role") === "tabpanel"; });
      var trigs = triggers(), kids = [];
      for (var i = 0; i < trigs.length; i++) {
        var p = panels[i];
        if (!p || trigs[i].getAttribute("data-oui-value") !== v || p.getAttribute("data-state") === "active") continue;
        kids[i] = OUI.pane(p.getAttribute("data-oui-pane"));
        if (!kids[i] && !OUI.standalone()) return;
      }
      trigs.forEach(function (t, i) {
        var sel = t.getAttribute("data-oui-value") === v;
        t.setAttribute("aria-selected", String(sel));
        t.setAttribute("data-state", sel ? "active" : "inactive");
        var p = panels[i];
        if (!p || (p.getAttribute("data-state") === "active") === sel) return;
        var n = p.cloneNode(false);
        n.setAttribute("data-state", sel ? "active" : "inactive");
        n.hidden = !sel;
        if (sel && kids[i]) n.appendChild(kids[i]);
        OUI.morph(p, n);
      });
    };
    function itemFocus(trigger) {
      triggers().forEach(function (t) { t.setAttribute("tabindex", t === trigger ? "0" : "-1"); });
    }
    function focusFirst(cands) {
      var prev = document.activeElement;
      for (var i = 0; i < cands.length; i++) {
        if (cands[i] === prev) return;
        cands[i].focus();
        if (document.activeElement !== prev) return;
      }
    }
    list.addEventListener("mousedown", function (e) {
      clickFocus = true;
      var t = e.target.closest("[role=tab]");
      if (!t || t.parentNode !== list) return;
      if (t.disabled) { e.preventDefault(); return; }
      itemFocus(t);
      if (e.button === 0 && e.ctrlKey === false) { t.focus(); select(t); } else e.preventDefault();
    });
    list.addEventListener("focusin", function (e) {
      var t = e.target;
      if (t === list) {
        if (!clickFocus && list.getAttribute("tabindex") !== "-1") {
          var ev = new CustomEvent("rovingFocusGroup.onEntryFocus", { bubbles: false, cancelable: true });
          list.dispatchEvent(ev);
          if (!ev.defaultPrevented) {
            var items = triggers().filter(function (x) { return !x.disabled; });
            var active = items.filter(function (x) { return x.getAttribute("data-state") === "active"; })[0];
            var current = items.filter(function (x) { return x.getAttribute("tabindex") === "0"; })[0];
            focusFirst([active, current].concat(items).filter(Boolean));
          }
        }
        clickFocus = false;
        return;
      }
      clickFocus = false;
      if (t.parentNode !== list || t.getAttribute("role") !== "tab") return;
      itemFocus(t);
      if (t.getAttribute("data-state") !== "active" && !t.disabled) select(t);
    });
    list.addEventListener("focusout", function () { list.setAttribute("tabindex", "0"); });
    var KEYS = { ArrowLeft: "prev", ArrowRight: "next", PageUp: "first", Home: "first", PageDown: "last", End: "last" };
    list.addEventListener("keydown", function (e) {
      var t = e.target;
      if (t.parentNode !== list || t.getAttribute("role") !== "tab") return;
      if (e.key === "Tab" && e.shiftKey) { list.setAttribute("tabindex", "-1"); return; }
      if (e.key === " " || e.key === "Enter") { if (!t.disabled) select(t); }
      var intent = KEYS[e.key];
      if (!intent || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
      e.preventDefault();
      var c = triggers().filter(function (x) { return !x.disabled; });
      if (intent === "last") c.reverse();
      else if (intent === "prev" || intent === "next") {
        if (intent === "prev") c.reverse();
        var idx = c.indexOf(t);
        c = c.map(function (_, i) { return c[(idx + 1 + i) % c.length]; });
      }
      setTimeout(function () { focusFirst(c); });
    });
    // Center the clicked trigger.
    list.addEventListener("click", function (e) {
      var t = e.target.closest("[role=tab]");
      if (!t) return;
      list.scrollTo({ left: t.offsetLeft - list.clientWidth / 2 + t.offsetWidth / 2, behavior: "smooth" });
    });

    function updateIndicator(animated) {
      var active = list.querySelector('[role="tab"][data-state="active"]');
      if (!active) return;
      indicator.style.transition = animated
        ? "transform 0.25s cubic-bezier(0.4, 0, 0.2, 1), width 0.25s cubic-bezier(0.4, 0, 0.2, 1)" : "none";
      indicator.style.width = active.offsetWidth + "px";
      indicator.style.transform = "translateX(" + (active.offsetLeft - list.scrollLeft) + "px)";
      indicator.style.opacity = "1";
    }
    var left = null, right = null;
    function checkScroll() {
      var showL = list.scrollLeft > 0;
      var showR = list.scrollLeft < list.scrollWidth - list.clientWidth - 1;
      left = container.querySelector(":scope > .openui-tabs-scroll-button-container-left");
      right = container.querySelector(":scope > .openui-tabs-scroll-button-container-right");
      if (showL && !left) {
        left = jsEl('<div class="openui-tabs-scroll-button-container-left">' + tabs.getAttribute("data-oui-scroll-left") + "</div>");
        container.insertBefore(left, list);
      } else if (!showL && left) left.remove();
      if (showR && !right) {
        right = jsEl('<div class="openui-tabs-scroll-button-container-right">' + tabs.getAttribute("data-oui-scroll-right") + "</div>");
        container.appendChild(right);
      } else if (!showR && right) right.remove();
    }
    container.addEventListener("click", function (e) {
      if (e.target.closest(".openui-tabs-scroll-left")) list.scrollBy({ left: -120, behavior: "smooth" });
      else if (e.target.closest(".openui-tabs-scroll-right")) list.scrollBy({ left: 120, behavior: "smooth" });
    });
    checkScroll();
    updateIndicator(false);
    list.addEventListener("scroll", function () { checkScroll(); updateIndicator(false); });
    new ResizeObserver(function () { checkScroll(); updateIndicator(false); }).observe(list);
    new MutationObserver(function () { updateIndicator(true); })
      .observe(list, { attributes: true, subtree: true, attributeFilter: ["data-state"] });
  });

  // Accordion / SectionBlock (Radix Accordion, type single collapsible | multiple)

  OUI.behavior("[data-oui-collapsible]", initCollapsible);

  var ACCORDION_KEYS = ["Home", "End", "ArrowDown", "ArrowUp", "ArrowLeft", "ArrowRight"];
  OUI.behavior("[data-oui-accordion]", function (acc) {
    if (acc.__ouiAccordion) return;
    acc.__ouiAccordion = true;
    var multiple = acc.getAttribute("data-oui-accordion") === "multiple";
    var key = acc.getAttribute("data-oui-key"), ikey = acc.getAttribute("data-oui-key-interacted");
    function items() {
      return Array.prototype.slice.call(acc.children).filter(function (x) { return x.hasAttribute("data-oui-value"); });
    }
    function triggerOf(item) { return item.querySelector(":scope > h3 > button"); }
    // Standalone page: open/close items here, as the server would (layout2.go layAccordion,
    // laySectionBlock); the collapsible content goes through the same morph hook (exit
    // animation, measured size) as a server render.
    acc.__ouiLocal = function (d) {
      var raw = d[key];
      if (raw == null) return;
      var open = multiple ? JSON.parse(raw) : (raw === "" ? [] : [raw]);
      var its = items(), kids = [];
      function contentOf(item) {
        return Array.prototype.filter.call(item.children, function (x) { return x.hasAttribute("data-oui-collapsible"); })[0];
      }
      for (var i = 0; i < its.length; i++) {
        var c = contentOf(its[i]);
        if (!c || its[i].getAttribute("data-state") === "open" || open.indexOf(its[i].getAttribute("data-oui-value")) < 0) continue;
        kids[i] = OUI.pane(c.getAttribute("data-oui-pane"));
        if (!kids[i] && !OUI.standalone()) return;
      }
      its.forEach(function (item, idx) {
        var isOpen = open.indexOf(item.getAttribute("data-oui-value")) >= 0;
        var st = isOpen ? "open" : "closed";
        var h3 = item.querySelector(":scope > h3"), b = triggerOf(item);
        var content = contentOf(item);
        if (item.getAttribute("data-state") === st) return;
        item.setAttribute("data-state", st);
        h3.setAttribute("data-state", st);
        b.setAttribute("aria-expanded", String(isOpen));
        b.setAttribute("data-state", st);
        if (isOpen && content) b.setAttribute("aria-controls", content.id); else b.removeAttribute("aria-controls");
        if (!content) return;
        var n = content.cloneNode(false);
        n.setAttribute("data-state", st);
        n.hidden = !isOpen;
        if (isOpen && kids[idx]) n.appendChild(kids[idx]);
        OUI.morph(content, n);
      });
    };
    acc.addEventListener("click", function (e) {
      var b = e.target.closest("button[data-radix-collection-item]");
      if (!b || !own(b, acc, "[data-oui-accordion]")) return;
      var item = b.parentNode.parentNode;
      var v = item.getAttribute("data-oui-value"), open = item.getAttribute("data-state") === "open";
      var d = {};
      if (multiple) {
        var vals = items().filter(function (x) { return x.getAttribute("data-state") === "open"; })
          .map(function (x) { return x.getAttribute("data-oui-value"); });
        vals = open ? vals.filter(function (x) { return x !== v; }) : vals.concat([v]);
        d[key] = JSON.stringify(vals);
      } else {
        d[key] = open ? "" : v;
      }
      d[ikey] = "1";
      report(acc, d);
    });
    acc.addEventListener("keydown", function (e) {
      if (ACCORDION_KEYS.indexOf(e.key) < 0) return;
      var trigs = items().map(triggerOf).filter(function (x) { return x && !x.disabled; });
      var idx = trigs.indexOf(e.target);
      if (idx < 0) return;
      e.preventDefault();
      var n = idx, end = trigs.length - 1;
      switch (e.key) {
        case "Home": n = 0; break;
        case "End": n = end; break;
        case "ArrowDown": n = idx + 1 > end ? 0 : idx + 1; break;
        case "ArrowUp": n = idx - 1 < 0 ? end : idx - 1; break;
      }
      trigs[n].focus();
    });
  });

  // Carousel (components/Carousel) and ListedSources.

  function carouselScroll(content, direction) {
    var items = Array.prototype.slice.call(content.children);
    if (!items.length) return;
    var cr = content.getBoundingClientRect();
    var vis = -1;
    for (var i = 0; i < items.length; i++) if (items[i].getBoundingClientRect().left >= cr.left) { vis = i; break; }
    var cur = vis === -1 ? items.length - 1 : vis;
    var target = direction === "left" ? Math.max(0, cur - 1) : Math.min(items.length - 1, cur + 1);
    var t = items[target];
    if (t) content.scrollTo({ left: t.offsetLeft, behavior: "smooth" });
  }

  OUI.behavior("[data-oui-carousel]", function (car) {
    if (car.__ouiCarousel) return;
    car.__ouiCarousel = true;
    var content = car.querySelector(":scope > .openui-carousel-content");
    var prevHTML = car.getAttribute("data-oui-prev"), nextHTML = car.getAttribute("data-oui-next");
    var sources = car.parentNode && car.parentNode.hasAttribute("data-oui-sources") ? car.parentNode : null;
    function btn(side) { return car.querySelector(":scope > .openui-carousel-button-" + side); }
    function handle() {
      // A file edit can remove the carousel; its observers still fire once for the detached node.
      if (!car.isConnected) return;
      var canL = content.scrollLeft > 0;
      var canR = Math.ceil(content.scrollLeft) + content.offsetWidth < content.scrollWidth;
      content.classList.toggle("openui-carousel-content--mask-left", canL);
      content.classList.toggle("openui-carousel-content--mask-right", canR);
      if (prevHTML) {
        var l = btn("left"), r = btn("right");
        if (canL && !l) {
          l = jsEl('<div class="openui-carousel-button openui-carousel-button-left">' + prevHTML + "</div>");
          car.insertBefore(l, r || null);
        } else if (!canL && l) l.remove();
        if (canR && !r) car.appendChild(jsEl('<div class="openui-carousel-button openui-carousel-button-right">' + nextHTML + "</div>"));
        else if (!canR && r) r.remove();
      }
      if (sources) sourcesButtons(sources, canL, canR);
    }
    car.addEventListener("click", function (e) {
      var b = e.target.closest(".openui-carousel-button");
      if (!b || b.parentNode !== car) return;
      carouselScroll(content, b.classList.contains("openui-carousel-button-left") ? "left" : "right");
    });
    if (sources) {
      sources.addEventListener("click", function (e) {
        var b = e.target.closest(".openui-listed-sources-header__buttons button");
        if (!b) return;
        carouselScroll(content, b === b.parentNode.firstElementChild ? "left" : "right");
      });
    }
    handle();
    new ResizeObserver(handle).observe(content);
    new MutationObserver(handle).observe(content, { childList: true, subtree: true });
    content.addEventListener("scroll", handle);
  });

  function sourcesButtons(sources, canL, canR) {
    var header = sources.querySelector(":scope > .openui-listed-sources-header");
    if (!header) return;
    var box = header.querySelector(":scope > .openui-listed-sources-header__buttons");
    if (!(canL || canR)) { if (box) box.remove(); return; }
    if (!box) {
      box = jsEl('<div class="openui-listed-sources-header__buttons">' + header.getAttribute("data-oui-left") +
        header.getAttribute("data-oui-right") + "</div>");
      header.appendChild(box);
    }
    box.children[0].disabled = !canL;
    box.children[1].disabled = !canR;
  }

  // ListedSourceItem: open the source (safeOpenUrl) on click / Enter / Space.
  var DANGEROUS = /^\s*(?:javascript|data|vbscript|file)\s*:/i;
  function openSource(el) {
    var url = el.getAttribute("data-oui-source-url");
    if (typeof url !== "string") return;
    var t = url.trim();
    if (!t || DANGEROUS.test(t.replace(/[\u0000-\u001F\u007F]/g, ""))) return;
    window.open(t, "_blank", "noopener,noreferrer");
  }
  document.addEventListener("click", function (e) {
    var s = e.target.closest && e.target.closest(".openui-listed-source-item[data-oui-source-url]");
    if (s) openSource(s);
  });
  document.addEventListener("keydown", function (e) {
    var s = e.target.closest && e.target.closest(".openui-listed-source-item[data-oui-source-url]");
    if (s && s === e.target && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); openSource(s); }
  });

  // SourceFaviconImage: globe fallback on error or Google's 16x16 placeholder.
  OUI.behavior("img[data-oui-fallback]", function (img) {
    if (img.__ouiFallbackBound) return;
    img.__ouiFallbackBound = true;
    function fallback() {
      var p = img.parentNode;
      if (!p) return;
      p.__ouiFallback = img.getAttribute("src");
      img.outerHTML = img.getAttribute("data-oui-fallback");
    }
    function check() { if (img.naturalWidth <= 16 && img.naturalHeight <= 16) fallback(); }
    if (img.complete) { if (img.naturalWidth === 0) fallback(); else check(); return; }
    img.addEventListener("error", fallback);
    img.addEventListener("load", check);
  });

  // Modal (createPortal to document.body, focus on open, Escape)

  // Hosts filled since the last full sync (a scan can run before the swap's full sync).
  var fresh = {};
  function syncPortals(full) {
    var r = root();
    if (!r) return;
    var seen = fresh;
    if (full) fresh = {};
    var srcs = r.querySelectorAll("[data-oui-portal]");
    for (var i = 0; i < srcs.length; i++) {
      var src = srcs[i], key = src.getAttribute("data-oui-portal"), node = src.firstElementChild;
      seen[key] = true;
      src.remove();
      if (!node) continue;
      node.setAttribute("data-oui-portal-host", key);
      var host = findHost(key);
      if (host) {
        if (window.Idiomorph) Idiomorph.morph(host, node, { morphStyle: "outerHTML" });
        host = findHost(key);
      } else {
        document.body.appendChild(node);
        host = node;
        var dlg = host.querySelector("[data-oui-modal]");
        if (dlg) dlg.focus();
      }
      if (window.htmx) htmx.process(host);
      if (OUI.scan) OUI.scan(host);
    }
    if (full) {
      var hosts = document.querySelectorAll("body > [data-oui-portal-host]");
      for (var j = 0; j < hosts.length; j++) if (!seen[hosts[j].getAttribute("data-oui-portal-host")]) hosts[j].remove();
    }
  }
  function findHost(key) {
    var hosts = document.querySelectorAll("body > [data-oui-portal-host]");
    for (var i = 0; i < hosts.length; i++) if (hosts[i].getAttribute("data-oui-portal-host") === key) return hosts[i];
    return null;
  }
  OUI.behavior("[data-oui-portal]", function () { syncPortals(false); });
  document.addEventListener("DOMContentLoaded", function () { syncPortals(true); });
  // SSE pushes swap through htmx too, so afterSwap covers them. A second full sync for the
  // same swap would find the sources already moved and remove the hosts.
  document.addEventListener("htmx:afterSwap", function () { syncPortals(true); });
  document.addEventListener("keydown", function (e) {
    if (e.key !== "Escape") return;
    var mods = document.querySelectorAll("body > [data-oui-portal-host] [data-oui-modal]");
    for (var i = 0; i < mods.length; i++) {
      if (OUI.standalone()) closeLocal(mods[i]); else OUI.send(mods[i], "close");
    }
  });
  // Standalone page: a modal that is open in the export closes here (upstream sets its open
  // binding to false, which unmounts it); there is no server to store the binding.
  function closeLocal(el) {
    var host = el.closest("[data-oui-portal-host]");
    if (host) host.remove();
  }
  document.addEventListener("click", function (e) {
    if (!OUI.standalone() || !e.target.closest) return;
    var b = e.target.closest("body > [data-oui-portal-host] .openui-modal-overlay, body > [data-oui-portal-host] .openui-modal-close");
    if (!b) return;
    e.stopPropagation();
    closeLocal(b);
  }, true);
})();

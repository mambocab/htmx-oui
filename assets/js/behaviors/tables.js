// Tables group: client-only state of components/Table ScrollableTable and components/EditableTable
// (horizontal scroll measurement and controls; EditableTable cell selection/editing lives in
// the server state and is driven by the events posted below).
(function () {
  "use strict";
  var CHEVRON = {
    left: '<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="lucide lucide-chevron-left" aria-hidden="true"><path d="m15 18-6-6 6-6"></path></svg>',
    right: '<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="lucide lucide-chevron-right" aria-hidden="true"><path d="m9 18 6-6-6-6"></path></svg>'
  };
  // Class names of the two scrollable variants.
  var KINDS = {
    plain: { container: "openui-scrollable-table-scroll-container", ctl: "openui-scrollable-table-control",
      left: "openui-scrollable-table-control-left", right: "openui-scrollable-table-control-right",
      dis: "openui-scrollable-table-control-disabled" },
    editable: { container: "openui-editable-table-scroll-container", ctl: "openui-editable-table-scroll-control",
      left: "openui-editable-table-scroll-control--left", right: "openui-editable-table-scroll-control--right",
      dis: "openui-editable-table-scroll-control--disabled" }
  };
  function kindOf(w) { return w.classList.contains("openui-editable-table-wrapper") ? KINDS.editable : KINDS.plain; }
  function containerOf(w, k) {
    for (var i = 0; i < w.children.length; i++) if (w.children[i].classList.contains(k.container)) return w.children[i];
    return null;
  }

  function makeControl(k, side) {
    var d = document.createElement("div");
    d.className = k.ctl + " " + k[side];
    var b = document.createElement("button");
    b.className = "openui-icon-button openui-icon-button-secondary openui-icon-button-small openui-icon-button-square";
    b.setAttribute("aria-label", side === "left" ? "Scroll left" : "Scroll right");
    var s = document.createElement("span");
    s.className = "openui-icon-button-icon";
    s.innerHTML = CHEVRON[side];
    b.appendChild(s);
    d.appendChild(b);
    return d;
  }

  // Render the measured state into wrapper w (or into a morph target with the same shape).
  function apply(w, st, k) {
    var c = containerOf(w, k);
    if (!c) return;
    var ctls = [];
    for (var i = 0; i < w.children.length; i++) if (w.children[i].classList.contains(k.ctl)) ctls.push(w.children[i]);
    if (st.scrollable && ctls.length === 0) {
      ctls = [makeControl(k, "left"), makeControl(k, "right")];
      w.insertBefore(ctls[0], c);
      w.insertBefore(ctls[1], c);
    } else if (!st.scrollable) {
      for (var j = 0; j < ctls.length; j++) ctls[j].remove();
      ctls = [];
    }
    if (ctls.length === 2) {
      var flags = [st.canLeft, st.canRight];
      for (var m = 0; m < 2; m++) {
        ctls[m].classList.toggle(k.dis, !flags[m]);
        var btn = ctls[m].querySelector("button");
        if (flags[m]) btn.removeAttribute("disabled"); else btn.setAttribute("disabled", "");
      }
    }
    var t = c.querySelector("table");
    if (t) t.style.width = st.scrollable ? "max-content" : "100%";
  }

  function compute(w) {
    var k = kindOf(w), c = containerOf(w, k), st = w.__ouiScroll;
    if (!c) return;
    st.scrollable = c.scrollWidth > c.clientWidth;
    st.canLeft = c.scrollLeft > 0;
    st.canRight = c.scrollLeft < c.scrollWidth - c.clientWidth - 1;
    var ths = w.querySelectorAll("thead th");
    var lefts = [];
    if (ths.length) {
      var cr = c.getBoundingClientRect();
      for (var i = 0; i < ths.length; i++) {
        var l = Math.max(0, Math.round(ths[i].getBoundingClientRect().left - cr.left + c.scrollLeft));
        if (lefts.indexOf(l) < 0) lefts.push(l);
      }
      lefts.sort(function (a, b) { return a - b; });
    }
    st.lefts = lefts;
    apply(w, st, k);
  }

  function onScroll(w) {
    var k = kindOf(w), c = containerOf(w, k), st = w.__ouiScroll;
    st.canLeft = c.scrollLeft > 0;
    st.canRight = c.scrollLeft < c.scrollWidth - c.clientWidth - 1;
    apply(w, st, k);
  }

  function scrollBy(w, dir) {
    var k = kindOf(w), c = containerOf(w, k), st = w.__ouiScroll;
    if (!c || st.lefts.length === 0) return;
    var cur = c.scrollLeft, max = c.scrollWidth - c.clientWidth;
    if (dir > 0) {
      var target;
      for (var i = 0; i < st.lefts.length; i++) if (st.lefts[i] > cur + 1) { target = st.lefts[i]; break; }
      var next = typeof target === "number" ? target : max;
      c.scrollTo({ left: Math.min(next, max), behavior: "smooth" });
    } else {
      var prev = 0;
      for (var j = 0; j < st.lefts.length; j++) if (st.lefts[j] < cur - 1) prev = st.lefts[j];
      c.scrollTo({ left: Math.max(0, prev), behavior: "smooth" });
    }
  }

  // React runs the measuring effect on mount and again when its dependencies change (the
  // server marks those with data-oui-fp). On mount the effect and the ResizeObserver's first
  // callback both measure the initial DOM; after a change the effect measures the current DOM
  // and replaces the observer, whose first callback measures again after the re-render. The
  // old observer goes with it, so a size change from before (the table grew) is not measured.
  OUI.behavior(".openui-scrollable-table-wrapper, .openui-editable-table-wrapper", function (w) {
    var fp = w.getAttribute("data-oui-fp") || "";
    if (!w.__ouiScroll) {
      var k = kindOf(w), c = containerOf(w, k);
      if (!c) return;
      w.__ouiScroll = { scrollable: false, canLeft: false, canRight: false, lefts: [] };
      w.__ouiFp = fp;
      c.addEventListener("scroll", function () { onScroll(w); });
      w.addEventListener("click", function (e) {
        var ctl = e.target.closest && e.target.closest("." + k.ctl);
        if (!ctl || ctl.parentNode !== w) return;
        var btn = ctl.querySelector("button");
        if (!btn || btn.disabled || !btn.contains(e.target)) return;
        scrollBy(w, ctl.classList.contains(k.left) ? -1 : 1);
      });
      compute(w);
      var first = true;
      w.__ouiRO = new ResizeObserver(function () { if (first) { first = false; return; } compute(w); });
      w.__ouiRO.observe(c);
      return;
    }
    if (fp !== w.__ouiFp) {
      w.__ouiFp = fp;
      compute(w);
      var c2 = containerOf(w, kindOf(w));
      if (w.__ouiRO) w.__ouiRO.disconnect();
      w.__ouiRO = new ResizeObserver(function () { compute(w); });
      if (c2) w.__ouiRO.observe(c2);
    }
  });

  // EditableDateCell: toDate(value) and formatSingleDate (date-fns "MMM d, yyyy") need the
  // browser's Date parsing and time zone, so the text is computed here from the raw value.
  var MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
  function toDate(raw) {
    var v = raw.indexOf("n:") === 0 ? Number(raw.slice(2)) : raw;
    if (v === "" && raw === "") return undefined;
    var d = new Date(v);
    return isNaN(d.getTime()) ? undefined : d;
  }
  function pad(n, w) { var s = String(Math.abs(n)); while (s.length < w) s = "0" + s; return (n < 0 ? "-" : "") + s; }
  function fixDate(box) {
    var raw = box.getAttribute("data-oui-et-date");
    if (raw === null) return;
    // "" is a string: new Date("") is invalid. A missing value has no attribute value either.
    var d = raw === "" ? undefined : toDate(raw);
    var input = box.firstElementChild, span = input && input.firstElementChild;
    if (!span) return;
    var text = d ? MONTHS[d.getMonth()] + " " + d.getDate() + ", " + pad(d.getFullYear(), 4) : "Select a date";
    if (span.textContent !== text) span.textContent = text;
    input.classList.toggle("openui-date-picker-renderer-floating-input-container-has-no-selected-date", !d);
  }
  OUI.behavior("[data-oui-et-date]", fixDate);

  // EditableTable: selection and editing (state is on the server; see c_tables_editable.go)
  function cellOf(w, t) {
    var c = t && t.closest ? t.closest(".openui-editable-table-cell-base") : null;
    return c && w.contains(c) ? c : null;
  }
  function outline(cell) { return cell.querySelector(":scope > .openui-editable-table-cell-outline-top"); }
  function isSel(cell) { var o = outline(cell); return !!o && o.classList.contains("openui-editable-table-cell-outline-top-selected"); }
  function isEdit(cell) { var o = outline(cell); return !!o && o.classList.contains("openui-editable-table-cell-outline-top-editing"); }
  function typeOf(cell) { return cell.getAttribute("data-oui-type") || "text"; }
  function send(w, cell, op, extra) {
    var d = { op: op };
    if (cell) { d.row = cell.getAttribute("data-oui-row"); d.col = cell.getAttribute("data-oui-col"); }
    for (var k in extra) d[k] = extra[k];
    w.__ouiPending = (w.__ouiPending || 0) + 1;
    OUI.send(w, "cell", null, d);
  }
  function inputOf(cell) { return cell.querySelector(":scope > input.openui-editable-table-cell-input"); }
  function anyEditing(w) { return !!w.querySelector(".openui-editable-table-cell-outline-top-editing"); }
  function anySelected(w) { return !!w.querySelector(".openui-editable-table-cell-outline-top-selected"); }

  // useEditableCellKeyboard (+ the select/date cells' wrappers): which keys it handles.
  function handledKey(cell, e) {
    var t = typeOf(cell), editing = isEdit(cell);
    if (editing) {
      if (t === "select") return e.key === "Tab" || e.key === "Escape" || e.key === "Enter";
      return e.key === "Enter" || e.key === "Tab" || e.key === "Escape";
    }
    if (!isSel(cell)) return false;
    switch (e.key) {
      case "Enter": case "F2": case "Tab": case "ArrowUp": case "ArrowDown": case "ArrowLeft": case "ArrowRight": return true;
    }
    return e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey;
  }

  // Start editing a text/number/url cell in the browser right away, as React does in the same
  // event, so keys typed before the server's render land in the input. The server renders the
  // same input; the morph keeps the focused input's value.
  function optimisticEdit(w, cell, initial) {
    var t = typeOf(cell);
    if (t === "select" || t === "date-single" || isEdit(cell)) return;
    var kids = Array.prototype.slice.call(cell.children);
    for (var i = 0; i < kids.length; i++) {
      var k = kids[i];
      if (/openui-editable-table-cell-outline-(top|bottom|left|right)/.test(k.className)) {
        var side = k.className.match(/outline-(top|bottom|left|right)/)[1];
        k.classList.add("openui-editable-table-cell-outline-" + side + "-selected", "openui-editable-table-cell-outline-" + side + "-editing");
      } else k.remove();
    }
    var inp = document.createElement("input");
    inp.type = t === "number" ? "number" : t === "url" ? "url" : "text";
    inp.setAttribute("value", initial);
    inp.className = "openui-editable-table-cell-input";
    cell.appendChild(inp);
    w.__ouiFocusKey = cell.getAttribute("data-oui-row") + "\u0000" + cell.getAttribute("data-oui-col") + "\u0000true";
    inp.focus();
    inp.select();
  }
  // Select a cell in the browser right away (the server renders the same on its response), so
  // keys typed meanwhile go to it as they do upstream.
  function optimisticSelect(w, cell) {
    var outs = w.querySelectorAll(".openui-editable-table-cell-outline-top-selected, .openui-editable-table-cell-outline-bottom-selected, .openui-editable-table-cell-outline-left-selected, .openui-editable-table-cell-outline-right-selected");
    for (var i = 0; i < outs.length; i++) {
      if (isEdit(outs[i].parentNode)) continue;
      outs[i].className = outs[i].className.replace(/\s*openui-editable-table-cell-outline-\w+-selected/g, "");
    }
    var kids = cell.children;
    for (var j = 0; j < kids.length; j++) {
      var m = kids[j].className.match(/^openui-editable-table-cell-outline-(top|bottom|left|right)$/);
      if (m) kids[j].classList.add("openui-editable-table-cell-outline-" + m[1] + "-selected");
    }
    w.__ouiFocusKey = cell.getAttribute("data-oui-row") + "\u0000" + cell.getAttribute("data-oui-col") + "\u0000false";
    cell.focus();
  }
  // The cell a navigation key moves to (handleNavigate: clamped to the table).
  function navTarget(w, cell, dir) {
    var rows = [].slice.call(w.querySelectorAll("tbody > tr")), tr = cell.closest("tr");
    var cells = [].slice.call(tr.querySelectorAll(".openui-editable-table-cell-base"));
    var r = rows.indexOf(tr), ci = cells.indexOf(cell);
    if (r < 0 || ci < 0) return null;
    if (dir === "up") r = Math.max(0, r - 1);
    else if (dir === "down") r = Math.min(rows.length - 1, r + 1);
    else if (dir === "left") ci = Math.max(0, ci - 1);
    else ci = Math.min(cells.length - 1, ci + 1);
    return rows[r].querySelectorAll(".openui-editable-table-cell-base")[ci] || null;
  }
  function navDir(e) {
    switch (e.key) {
      case "Tab": return e.shiftKey ? "left" : "right";
      case "ArrowUp": return "up";
      case "ArrowDown": return "down";
      case "ArrowLeft": return "left";
      case "ArrowRight": return "right";
    }
    return "";
  }
  // Finish editing a text/number/url cell in the browser right away (onSave, then onNavigate in
  // the same event), so keys typed before the server's render go to the next cell as they do
  // upstream. The server renders the saved value.
  function optimisticFinish(w, cell, value) {
    cell.__ouiCancelled = true; // the input's removal is not a blur that saves again
    var kids = Array.prototype.slice.call(cell.children);
    for (var i = 0; i < kids.length; i++) {
      var k = kids[i];
      if (/openui-editable-table-cell-outline-(top|bottom|left|right)/.test(k.className)) {
        k.className = k.className.replace(/\s*openui-editable-table-cell-outline-\w+-(selected|editing)/g, "");
      } else k.remove();
    }
    var sp = document.createElement("span");
    sp.className = "openui-editable-table-display-text";
    sp.textContent = value;
    cell.appendChild(sp);
    cell.__ouiCancelled = false;
  }
  function displayValue(cell) {
    var sp = cell.querySelector(":scope > span, :scope > div > .openui-editable-table-display-url");
    return sp ? sp.textContent : "";
  }

  function setupEditable(w) {
    bindOutside();
    w.addEventListener("htmx:afterRequest", function (e) {
      if (e.detail.elt === w && w.__ouiPending > 0) w.__ouiPending--;
    });
    w.addEventListener("click", function (e) {
      var cell = cellOf(w, e.target);
      if (!cell) return;
      var t = typeOf(cell), editing = isEdit(cell);
      if (t === "date-single") {
        // onClickCapture: while editing the click reaches the DatePicker (its input toggles
        // the picker closed); otherwise it stops here.
        if (editing) return;
        e.stopPropagation();
        send(w, cell, "click");
        return;
      }
      if (t === "select") { if (!editing) send(w, cell, "click"); return; }
      // TextBaseEditableCell: the url cell's anchor (and the invalid-url span, which stops
      // propagation) handle their own click.
      if (e.target.closest("a") || e.target.closest(".openui-editable-table-display-url")) return;
      if (editing) return; // onStartEdit of the cell being edited changes nothing
      var wasSel = isSel(cell);
      send(w, cell, "click");
      if (wasSel) optimisticEdit(w, cell, displayValue(cell));
      else if (!anyEditing(w)) optimisticSelect(w, cell);
    }, true);

    w.addEventListener("keydown", function (e) {
      if (e.target === w) {
        // The table-level handler: Tab on the focused wrapper selects the first cell.
        if (e.key === "Tab" && !anyEditing(w)) {
          e.preventDefault();
          if (!anySelected(w)) {
            send(w, null, "tab");
            var first = w.querySelector("tbody .openui-editable-table-cell-base");
            if (first) optimisticSelect(w, first);
          }
        }
        return;
      }
      // Radix SelectTrigger: open keys (which only ask to open; the cell controls `open`)
      // prevent the button's native click.
      if (e.target.matches && e.target.matches("button[data-oui-et-select]") && ["Enter", " ", "ArrowUp", "ArrowDown"].indexOf(e.key) >= 0) e.preventDefault();
      var cell = cellOf(w, e.target);
      // Focus follows the selection on the next settle; until then keys belong to the
      // selected cell, which upstream focuses synchronously.
      var stale = (w.__ouiPending || 0) > 0;
      if (stale && cell && !isSel(cell) && !isEdit(cell)) {
        var o = w.querySelector(".openui-editable-table-cell-outline-top-selected");
        if (o) cell = o.parentNode;
      }
      if (!cell || !handledKey(cell, e)) return;
      e.preventDefault();
      var inp = inputOf(cell);
      if (e.key === "Escape" && isEdit(cell)) cell.__ouiCancelled = true;
      var selNotEdit = isSel(cell) && !isEdit(cell);
      send(w, cell, "key", { stale: stale ? "1" : "", sel: isSel(cell) ? "1" : "", edit: isEdit(cell) ? "1" : "", key: e.key, shift: e.shiftKey ? "1" : "", mod: e.ctrlKey || e.metaKey || e.altKey ? "1" : "",
        value: inp ? inp.value : "" });
      var target;
      if (selNotEdit) {
        if (e.key === "Enter" || e.key === "F2") optimisticEdit(w, cell, displayValue(cell));
        else if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) optimisticEdit(w, cell, e.key);
        else if (navDir(e) && (target = navTarget(w, cell, navDir(e)))) optimisticSelect(w, target);
      } else if (isEdit(cell) && inp && (e.key === "Enter" || e.key === "Tab")) {
        target = navTarget(w, cell, e.key === "Enter" ? "down" : e.shiftKey ? "left" : "right");
        optimisticFinish(w, cell, inp.value);
        if (target) optimisticSelect(w, target);
      }
    });

    // TextBaseEditableCell handleContainerBlur.
    w.addEventListener("focusout", function (e) {
      var cell = cellOf(w, e.target);
      if (!cell) return;
      var t = typeOf(cell);
      if (t === "select" || t === "date-single") return;
      if (cell.__ouiCancelled) { cell.__ouiCancelled = false; return; }
      if (!isEdit(cell)) return;
      if (e.relatedTarget && cell.contains(e.relatedTarget)) return;
      var inp = inputOf(cell);
      send(w, cell, "blur", { value: inp ? inp.value : "" });
      // onSave ends editing and the still-selected cell's effect takes focus in the same event.
      // Do it now: while requests are queued the morphs in between are skipped.
      if (!(e.relatedTarget && w.contains(e.relatedTarget)) && inp) {
        optimisticFinish(w, cell, inp.value);
        optimisticSelect(w, cell);
      }
    });

    // A controlled React input keeps its value attribute in sync.
    w.addEventListener("input", function (e) {
      var t = e.target;
      if (t.matches && t.matches("input.openui-editable-table-cell-input")) { t.__ouiTyped = true; t.setAttribute("value", t.value); }
    });

  }

  // Click outside a table deselects (not while a select/date popover is editing). One listener
  // for every table, so a table the page drops leaves nothing behind.
  function outsideClick(w, e) {
    // composedPath: the click's target may have been replaced by an optimistic edit.
    if (w.contains(e.target) || e.composedPath().indexOf(w) >= 0) return;
    if (!anySelected(w) && !anyEditing(w)) return;
    // isPortalCellEditing, as of the render after a popover's own outside-press closed it.
    var ed = w.querySelector(".openui-editable-table-cell-outline-top-editing");
    if (ed) {
      var t = typeOf(ed.parentNode);
      if (t === "select" && w.__ouiEtSel) return;
      if (t === "date-single") {
        var box = ed.parentNode.querySelector(".openui-date-picker-renderer-floating-container");
        if (!box || !box.__fmDate || box.__fmDate.open) return;
      }
    }
    send(w, null, "outside");
  }
  // Added when the first table sets up, so it runs after the document click listeners the
  // scripts add at load.
  var outsideBound = false;
  function bindOutside() {
    if (outsideBound) return;
    outsideBound = true;
    document.addEventListener("click", function (e) {
      var ws = document.querySelectorAll(".openui-editable-table-wrapper");
      for (var i = 0; i < ws.length; i++) if (ws[i].__ouiEt) outsideClick(ws[i], e);
    });
  }

  // The cells' focus effects: a newly selected cell takes focus; a cell that starts editing
  // focuses and selects its input.
  function focusEffects(w) {
    var o = w.querySelector(".openui-editable-table-cell-outline-top-selected");
    var cell = o ? o.parentNode : null;
    var key = cell ? cell.getAttribute("data-oui-row") + "\u0000" + cell.getAttribute("data-oui-col") + "\u0000" + isEdit(cell) : "";
    if (key !== w.__ouiFocusKey) {
      if (w.__ouiNoFocus) w.__ouiFocusKey = key; // the press that caused it moved focus later
      else focusCell(w, cell, key);
    }
    w.__ouiNoFocus = false;
    // Radix Select's focus restore (after unmount, i.e. after the cells' effects).
    var rf = w.__ouiEtRefocus;
    w.__ouiEtRefocus = null;
    if (rf) {
      var t = w.querySelector('[data-oui-row="' + rf[0] + '"][data-oui-col="' + CSS.escape(rf[1]) + '"] button[data-oui-et-select]');
      if (t) t.focus({ preventScroll: true });
    }
  }
  function focusCell(w, cell, key) {
    w.__ouiFocusKey = key;
    if (!cell) return;
    if (isEdit(cell)) {
      var inp = inputOf(cell);
      if (inp) { inp.focus(); if (inp.hasAttribute("data-oui-noselect")) { var n = inp.value.length; try { inp.setSelectionRange(n, n); } catch (x) {} } else inp.select(); }
    } else {
      cell.focus();
    }
  }

  document.addEventListener("htmx:afterSwap", function () {
    var ws = document.querySelectorAll(".openui-editable-table-wrapper");
    for (var i = 0; i < ws.length; i++) if (ws[i].__ouiEt) { focusEffects(ws[i]); syncSelect(ws[i]); }
    var a = document.activeElement;
    if (a && a.matches && a.matches("input.openui-editable-table-cell-input") && a.__ouiTyped && a.getAttribute("value") !== a.value) a.setAttribute("value", a.value);
  });
  // EditableSelectCell: Radix Select with open={isEditing}. The popover is forms.js's selectOpen.
  function syncSelect(w) {
    var o = w.querySelector(".openui-editable-table-cell-outline-top-editing");
    var cell = o && typeOf(o.parentNode) === "select" ? o.parentNode : null;
    var h = w.__ouiEtSel;
    if (h && (!cell || h.cell !== cell || !document.contains(h.trigger))) {
      w.__ouiEtSel = null;
      h.silent = true;
      h.handle.close(true);
      h.mo.disconnect();
      h = null;
    }
    if (!cell || h || !OUI.__fm) return;
    var trigger = cell.querySelector("button[data-oui-et-select]");
    if (!trigger) return;
    var cfg = JSON.parse(trigger.getAttribute("data-oui-et-select"));
    var st = { cell: cell, trigger: trigger, silent: false };
    st.handle = OUI.__fm.selectOpen(trigger, cfg, {
      itemClass: "openui-editable-table-select-item",
      onPick: function (v) { st.silent = true; send(w, cell, "pick", { value: v }); }
    });
    st.mo = new MutationObserver(function () {
      if (trigger.getAttribute("data-state") !== "closed") return;
      st.mo.disconnect();
      if (w.__ouiEtSel === st) w.__ouiEtSel = null;
      w.__ouiEtRefocus = [cell.getAttribute("data-oui-row"), cell.getAttribute("data-oui-col")];
      if (!st.silent) send(w, cell, "close");
    });
    st.mo.observe(trigger, { attributes: true, attributeFilter: ["data-state"] });
    w.__ouiEtSel = st;
  }
  // Keys in the open popover reach the cell's handler through React's portal bubbling.
  document.addEventListener("keydown", function (e) {
    var ws = document.querySelectorAll(".openui-editable-table-wrapper");
    for (var i = 0; i < ws.length; i++) {
      var w = ws[i], st = w.__ouiEtSel;
      if (!st || !e.target.closest) continue;
      var content = document.getElementById(st.trigger.getAttribute("aria-controls") || "");
      if (!content || !content.contains(e.target)) continue;
      if (e.key !== "Tab" && e.key !== "Enter") return; // Escape: Radix closes (-> "close")
      e.preventDefault();
      e.stopPropagation();
      st.silent = true;
      send(w, st.cell, "key", { sel: "1", edit: "1", key: e.key, shift: e.shiftKey ? "1" : "", mod: "", value: "" });
      st.handle.close(true);
      return;
    }
  }, true);
  // A press outside an open DatePicker closes it (setIsOpen(false) -> finish editing) and React's
  // focus effect runs inside that mousedown, before its default action moves focus to the
  // pressed element; here the render comes later, so the effect must not take focus.
  document.addEventListener("mousedown", function (e) {
    var ws = document.querySelectorAll(".openui-editable-table-wrapper");
    for (var i = 0; i < ws.length; i++) {
      var o = ws[i].querySelector(".openui-editable-table-cell-outline-top-editing");
      if (!o || typeOf(o.parentNode) !== "date-single") continue;
      var box = o.parentNode.querySelector(".openui-date-picker-renderer-floating-container");
      var menu = document.querySelector(".openui-date-picker-renderer-floating-content");
      if (box && !box.contains(e.target) && !(menu && menu.contains(e.target))) ws[i].__ouiNoFocus = true;
    }
  }, true);
  // Radix's trigger takes no focus from a mouse press.
  document.addEventListener("pointerdown", function (e) {
    var t = e.target.closest && e.target.closest("button[data-oui-et-select]");
    if (t && e.button === 0 && !e.ctrlKey && e.pointerType === "mouse") e.preventDefault();
  }, true);

  OUI.behavior(".openui-editable-table-wrapper", function (w) {
    if (!w.__ouiEt) { w.__ouiEt = true; w.__ouiFocusKey = ""; setupEditable(w); }
    focusEffects(w);
    syncSelect(w);
  });

  // A server re-render doesn't know the measured state: copy it into the incoming node so the
  // morph keeps the controls and the table width.
  var prevPreserve = OUI.preserve;
  OUI.preserve = function (oldNode, newNode) {
    if (prevPreserve && prevPreserve(oldNode, newNode) === false) return false;
    if (newNode.nodeType === 1 && newNode.hasAttribute("data-oui-et-date")) fixDate(newNode);
    // An EditableTable with more of its requests still queued shows what the user did since
    // (optimistic selection and editing): a render of an earlier step would undo keys typed
    // after it. Requests are answered in order (hx-sync queue), so the last answer applies.
    if (oldNode.__ouiEt && (oldNode.__ouiPending || 0) > 1) return false;
    if (oldNode.__ouiScroll && newNode.nodeType === 1 && newNode.classList.contains(oldNode.classList[0])) {
      apply(newNode, oldNode.__ouiScroll, kindOf(oldNode));
    }
    return true;
  };
  // Standalone page (docs/adr/0011): Table pagination swaps in the page's template, as the
  // server's page-prev / page-next handlers would re-render it (c_tables.go).
  document.addEventListener("click", function (e) {
    if (!OUI.standalone() || !e.target.closest) return;
    var b = e.target.closest("button[aria-label]");
    var out = b && b.parentNode && b.parentNode.parentNode;
    if (!out || !out.hasAttribute || !out.hasAttribute("data-oui-pages") || b.parentNode !== out.lastElementChild || b.disabled) return;
    var label = b.getAttribute("aria-label"), page = Number(out.getAttribute("data-oui-page") || "0");
    if (label === "Previous page") page--; else if (label === "Next page") page++; else return;
    var frag = OUI.pane(out.getAttribute("data-oui-pages") + "-" + page);
    var n = frag && frag.firstElementChild;
    if (n) OUI.morph(out, n);
  });
})();

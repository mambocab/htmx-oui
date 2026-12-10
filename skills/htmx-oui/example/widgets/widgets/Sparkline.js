// Sparkline: a small SVG line chart, no library. Without a color prop it takes its colours
// from the page's theme (api.theme()), so it follows dark mode.
(function () {
  var NS = "http://www.w3.org/2000/svg";
  var W = 240, H = 48, PAD = 5;

  function svg(tag, attrs) {
    var n = document.createElementNS(NS, tag);
    for (var k in attrs) n.setAttribute(k, attrs[k]);
    return n;
  }

  function draw(el, props, api) {
    var root = el.__spark;
    var values = (props.values || []).filter(function (v) { return typeof v === "number"; });
    var t = api.theme().tokens;
    var color = props.color || t.textInfoPrimary || "#2563eb";
    var dot = t.foreground || "#fff";
    root.label.textContent = props.label || "";
    root.label.hidden = !props.label;
    var s = root.svg;
    s.replaceChildren();
    if (!values.length) return;
    var min = Math.min.apply(null, values), max = Math.max.apply(null, values);
    var span = max - min || 1;
    var step = values.length > 1 ? (W - 2 * PAD) / (values.length - 1) : 0;
    var pts = values.map(function (v, i) { return [PAD + i * step, H - PAD - ((v - min) / span) * (H - 2 * PAD)]; });
    s.appendChild(svg("polyline", {
      points: pts.map(function (p) { return p.join(","); }).join(" "),
      fill: "none", stroke: color, "stroke-width": 2, "stroke-linejoin": "round", "stroke-linecap": "round",
    }));
    pts.forEach(function (p, i) {
      var sel = props.selected === i;
      var c = svg("circle", { cx: p[0], cy: p[1], r: sel ? 5 : 3, fill: sel ? color : dot, stroke: color, "stroke-width": 1.5, "data-index": i });
      c.style.cursor = "pointer";
      var t = svg("title", {});
      t.textContent = String(values[i]);
      c.appendChild(t);
      c.addEventListener("click", function () {
        if (api.streaming) return;
        var cur = api.props();
        if ("selected" in cur) api.set("selected", i);
        if (cur.onSelect) api.action("onSelect", "Point " + i + ": " + values[i]);
      });
      s.appendChild(c);
    });
  }

  OUI.widget("Sparkline", {
    mount: function (el, props, api) {
      var label = document.createElement("div");
      label.style.cssText = "font-size: 12px; opacity: .7; margin-bottom: 4px";
      var s = svg("svg", { viewBox: "0 0 " + W + " " + H });
      s.style.cssText = "display: block; width: 100%; max-width: 360px; height: auto; overflow: visible";
      el.replaceChildren(label, s);
      el.__spark = { label: label, svg: s };
      draw(el, props, api);
    },
    update: draw,
    unmount: function (el) { el.__spark = null; },
  });
})();

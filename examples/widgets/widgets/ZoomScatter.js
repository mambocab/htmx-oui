// ZoomScatter: a scatter plot drawn with d3 (bundled with htmx-oui; vendor.json lists
// d3.min.js). d3-zoom pans and zooms it. Colours come from the page's theme (api.theme()), so
// it follows dark mode. The zoom survives updates.
//
// It shows detail progressively (htmx-oui extras zoomable-views): what a point shows depends
// on its room on screen, in CSS px (the distance to its nearest neighbour at the current
// zoom), not on the zoom factor. Below LABEL_PX a point is a dot; from LABEL_PX its label
// fades in; from DETAIL_PX its values join it. A tap uses the same rule: a point with less
// room than LABEL_PX zooms towards it, a point showing its label is picked (selected,
// onSelect). Double-click zoom is off so a tap has one meaning; "Reset" zooms back out.
(function () {
  var W = 560, M = { top: 12, right: 16, bottom: 40, left: 48 };
  var LABEL_PX = 40, DETAIL_PX = 110, FADE = 0.25, MAX_K = 40;
  var clipIds = 0;

  function palette(t) {
    return t.defaultChartPalette || [t.textInfoPrimary, t.textPinkPrimary, t.textSuccessPrimary,
      t.textAlertPrimary, t.textPurplePrimary, t.textDangerPrimary];
  }
  function name(p) { return p.label || p.x + ", " + p.y; }

  function draw(el, props, api) {
    var d3 = api.lib("d3"), z = el.__zoomScatter, t = api.theme().tokens;
    var H = props.height || 280, iw = W - M.left - M.right, ih = H - M.top - M.bottom;
    var points = (props.points || []).filter(function (p) { return p && typeof p.x === "number" && typeof p.y === "number"; });
    z.svg.attr("viewBox", "0 0 " + W + " " + H);
    z.clip.attr("width", iw).attr("height", ih);
    z.area.attr("width", iw).attr("height", ih);
    z.plot.attr("transform", "translate(" + M.left + "," + M.top + ")");

    var pad = function (ext) { if (ext[0] == null) return [0, 1]; var d = (ext[1] - ext[0]) * 0.05 || 1; return [ext[0] - d, ext[1] + d]; };
    var x0 = d3.scaleLinear().domain(pad(d3.extent(points, function (p) { return p.x; }))).range([0, iw]);
    var y0 = d3.scaleLinear().domain(pad(d3.extent(points, function (p) { return p.y; }))).range([ih, 0]);
    var groups = Array.from(new Set(points.map(function (p) { return p.group || ""; })));
    var color = d3.scaleOrdinal(groups, palette(t));
    var muted = t.textNeutralSecondary, grid = t.borderDefault;

    // Each point's distance to its nearest neighbour at zoom 1, in svg units.
    var xy = points.map(function (p) { return [x0(p.x), y0(p.y)]; });
    var nn = xy.map(function () { return iw; });
    if (points.length > 1) {
      var del = d3.Delaunay.from(xy);
      nn = xy.map(function (a, i) {
        var best = Infinity;
        for (var j of del.neighbors(i)) best = Math.min(best, Math.hypot(a[0] - xy[j][0], a[1] - xy[j][1]));
        return best === Infinity ? iw : best;
      });
    }
    // Room in CSS px: the svg scales with its box, so convert svg units to CSS px.
    z.room = function (i, k) {
      var w = z.svg.node().getBoundingClientRect().width;
      return nn[i] * k * (w ? w / W : 1);
    };
    z.points = points;
    z.x0 = x0;
    z.y0 = y0;
    z.iw = iw;
    z.ih = ih;

    function render(tr) {
      var x = tr.rescaleX(x0), y = tr.rescaleY(y0);
      z.xAxis.attr("transform", "translate(0," + ih + ")").call(d3.axisBottom(x).ticks(6).tickSizeOuter(0));
      z.yAxis.call(d3.axisLeft(y).ticks(5).tickSizeOuter(0).tickSize(-iw));
      [z.xAxis, z.yAxis].forEach(function (a) {
        a.select(".domain").attr("stroke", muted);
        a.selectAll("text").attr("fill", muted).style("font", "11px sans-serif");
      });
      z.xAxis.selectAll(".tick line").attr("stroke", muted);
      z.yAxis.selectAll(".tick line").attr("stroke", grid);
      z.dots.selectAll("g.pt").attr("transform", function (p) { return "translate(" + x(p.x) + "," + y(p.y) + ")"; })
        .each(function (p, i) {
          var room = z.room(i, tr.k);
          // Fade the label in over the first FADE of the level, so it doesn't pop.
          var o = Math.max(0, Math.min(1, (room - LABEL_PX) / (LABEL_PX * FADE)));
          var left = x(p.x) > iw * 0.75; // near the right edge the label goes on the left
          d3.select(this).select("text").attr("opacity", o)
            .attr("x", left ? -8 : 8).attr("text-anchor", left ? "end" : "start")
            .text(room >= DETAIL_PX && p.label ? p.label + " (" + p.x + ", " + p.y + ")" : name(p));
        });
      z.reset.attr("visibility", tr.k === 1 && tr.x === 0 && tr.y === 0 ? "hidden" : "visible");
    }

    z.dots.selectAll("g.pt").data(points).join(function (enter) {
      var g = enter.append("g").attr("class", "pt").style("cursor", "pointer");
      g.append("circle").attr("class", "hit").attr("r", 12).attr("fill", "transparent");
      g.append("circle").attr("class", "dot").call(function (c) { c.append("title"); });
      g.append("text").attr("dy", "0.32em").style("font", "11px sans-serif").style("pointer-events", "none");
      return g;
    }).each(function (p) {
      var g = d3.select(this), sel = props.selected != null && props.selected === name(p);
      g.select("circle.dot").attr("r", sel ? 6.5 : 4.5)
        .attr("fill", color(p.group || "")).attr("fill-opacity", 0.85)
        .attr("stroke", sel ? t.textNeutralPrimary : t.foreground).attr("stroke-width", sel ? 2 : 1)
        .select("title").text(name(p) + (p.label ? ": " + p.x + ", " + p.y : ""));
      g.select("text").attr("fill", t.textNeutralPrimary);
    });

    z.xTitle.attr("x", M.left + iw / 2).attr("y", H - 6).attr("fill", muted).text(props.xLabel || "");
    z.yTitle.attr("transform", "translate(12," + (M.top + ih / 2) + ") rotate(-90)").attr("fill", muted).text(props.yLabel || "");
    z.reset.attr("x", W - M.right - 4).attr("y", M.top + 14).attr("fill", t.textInfoPrimary);

    z.zoom.extent([[0, 0], [iw, ih]]).translateExtent([[-iw, -ih], [2 * iw, 2 * ih]])
      .on("zoom", function (e) { render(e.transform); });
    render(d3.zoomTransform(z.plot.node()));
  }

  // A tap on a point: too small to read, zoom towards it; showing its label, pick it.
  function tap(el, i, api) {
    var d3 = api.lib("d3"), z = el.__zoomScatter, p = z.points[i];
    var tr = d3.zoomTransform(z.plot.node());
    if (z.room(i, tr.k) < LABEL_PX && tr.k < MAX_K) {
      var k = Math.min(tr.k * 3, MAX_K);
      var to = d3.zoomIdentity.translate(z.iw / 2, z.ih / 2).scale(k).translate(-z.x0(p.x), -z.y0(p.y));
      z.plot.transition().duration(450).call(z.zoom.transform, to);
      return;
    }
    if (api.streaming) return;
    var cur = api.props();
    if ("selected" in cur) api.set("selected", name(p));
    if (cur.onSelect) api.action("onSelect", name(p));
  }

  OUI.widget("ZoomScatter", {
    mount: function (el, props, api) {
      var d3 = api.lib("d3"), id = "oui-zoomscatter-clip-" + ++clipIds;
      var svg = d3.select(el).append("svg")
        .style("display", "block").style("width", "100%").style("height", "auto").style("user-select", "none");
      var clip = svg.append("defs").append("clipPath").attr("id", id).append("rect");
      var plot = svg.append("g");
      var yAxis = plot.append("g"), xAxis = plot.append("g");
      // The zoom listens on the plot; the area is its target between the points.
      var area = plot.append("rect").attr("fill", "transparent").style("cursor", "grab");
      var dots = plot.append("g").attr("clip-path", "url(#" + id + ")");
      var text = function () { return svg.append("text").attr("text-anchor", "middle").style("font", "12px sans-serif"); };
      var reset = svg.append("text").attr("class", "reset").attr("text-anchor", "end").style("font", "12px sans-serif")
        .style("cursor", "pointer").text("Reset");
      var zoom = d3.zoom().scaleExtent([1, MAX_K]);
      el.replaceChildren(svg.node());
      el.__zoomScatter = { svg: svg, clip: clip, plot: plot, xAxis: xAxis, yAxis: yAxis, area: area, dots: dots,
        xTitle: text(), yTitle: text(), reset: reset, zoom: zoom, LABEL_PX: LABEL_PX, DETAIL_PX: DETAIL_PX };
      plot.call(zoom).on("dblclick.zoom", null);
      // d3-zoom swallows the click that ends a drag, so a pan never picks a point.
      dots.on("click", function (e) {
        var g = e.target.closest("g.pt");
        if (g) tap(el, Array.prototype.indexOf.call(dots.node().children, g), api);
      });
      reset.on("click", function () { plot.transition().duration(300).call(zoom.transform, d3.zoomIdentity); });
      draw(el, props, api);
    },
    update: draw,
    unmount: function (el) {
      var z = el.__zoomScatter;
      if (z) z.plot.interrupt().on(".zoom", null);
      el.__zoomScatter = null;
    },
  });
})();

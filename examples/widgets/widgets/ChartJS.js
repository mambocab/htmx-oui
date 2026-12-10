// ChartJS: a Chart.js chart (Chart.js is bundled with htmx-oui; vendor.json lists it).
OUI.widget("ChartJS", {
  mount: function (el, props, api) {
    var box = document.createElement("div");
    box.style.position = "relative";
    var canvas = document.createElement("canvas");
    box.appendChild(canvas);
    el.replaceChildren(box);
    this._draw(el, box, canvas, props, api);
  },

  update: function (el, props, api) {
    var chart = el.__chart;
    var box = el.firstChild;
    if (!chart || chart.config.type !== props.type) {
      // Chart.js can't change a chart's type in place.
      if (chart) chart.destroy();
      this._draw(el, box, box.querySelector("canvas"), props, api);
      return;
    }
    box.style.height = (props.height || 260) + "px";
    chart.data = clone(props.data);
    chart.options = this._options(el, props, api);
    chart.update();
  },

  unmount: function (el) {
    if (el.__chart) el.__chart.destroy();
    el.__chart = null;
  },

  _draw: function (el, box, canvas, props, api) {
    var Chart = api.lib("Chart");
    box.style.height = (props.height || 260) + "px";
    el.__chart = new Chart(canvas, { type: props.type, data: clone(props.data), options: this._options(el, props, api) });
  },

  _options: function (el, props, api) {
    var o = Object.assign({ responsive: true, maintainAspectRatio: false }, clone(props.options) || {});
    o.onClick = function (evt, elements, chart) {
      if (api.streaming || !elements.length) return;
      var i = elements[0].index;
      var labels = chart.data.labels || [];
      var label = String(labels[i] !== undefined ? labels[i] : i);
      var cur = api.props();
      if ("selected" in cur) api.set("selected", label);
      if (cur.onSelect) api.action("onSelect", label);
    };
    return o;
  },
});

// Chart.js mutates the objects it is given.
function clone(v) { return v == null ? v : JSON.parse(JSON.stringify(v)); }

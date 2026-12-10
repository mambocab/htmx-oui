// Stand-in for react-ui's `useTheme()` (ThemeProvider context).
//
// Upstream's default themes (light and dark) carry no chart palettes, so every
// chart resolves its colors to the built-in OCEAN_DEFAULT ramp in both modes
// unless the host's theme file sets some; light/dark otherwise reaches the
// charts through CSS custom properties. The one JS-side use of the mode is the
// horizontal bar's internal line color. The mode follows upstream's
// useThemeModePreference: the `data-openui-theme` attribute on <html> when
// pinned, else the system color scheme (the same rule openui.css uses for its
// dark tokens). The host's token overrides (`serve --theme`, ADR 0012) are in
// <script type="application/json" id="oui-theme">: {"light": {...}, "dark": {...}}.
import { useSyncExternalStore } from "./runtime.js";

/** defaultLightTheme.textLabelXs (the same in dark) — the measurement-font fallback. */
const base = { textLabelXs: '400 12px/1.25 "Inter", sans-serif' };
let themes = null;
function themeFor(mode) {
  if (!themes) {
    let o = {};
    try {
      const el = document.getElementById("oui-theme");
      if (el) o = JSON.parse(el.textContent) || {};
    } catch {
      o = {};
    }
    themes = {
      light: Object.freeze({ ...base, ...(o.light || {}) }),
      dark: Object.freeze({ ...base, ...(o.dark || {}) }),
    };
  }
  return themes[mode] || themes.light;
}

const media = () =>
  typeof matchMedia === "function" ? matchMedia("(prefers-color-scheme: dark)") : null;

export function currentMode() {
  const attr = document.documentElement.getAttribute("data-openui-theme");
  if (attr === "light" || attr === "dark") return attr;
  return media()?.matches ? "dark" : "light";
}

const listeners = new Set();
let observer = null;
function notify() {
  for (const l of listeners) l();
}
function subscribe(fn) {
  listeners.add(fn);
  if (!observer) {
    observer = new MutationObserver(notify);
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-openui-theme"],
    });
    media()?.addEventListener("change", notify);
  }
  return () => listeners.delete(fn);
}

export function useTheme() {
  const mode = useSyncExternalStore(subscribe, currentMode);
  return { theme: themeFor(mode), mode, portalThemeClassName: "" };
}

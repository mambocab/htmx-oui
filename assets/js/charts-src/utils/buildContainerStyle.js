export function buildContainerStyle(chartStyle, fixedWidth, height) {
  const s = { ...chartStyle };
  if (typeof fixedWidth === "string") s["width"] = fixedWidth;
  if (typeof height === "string") s["height"] = height;
  return s;
}

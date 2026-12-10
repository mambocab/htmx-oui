// Module resolution hook for `npm run test:charts`: the chart sources under
// assets/js/charts-src import d3 packages by bare name; resolve them from this
// reference package's node_modules.
import { register } from "node:module";

register(
  "data:text/javascript," +
    encodeURIComponent(`
const base = ${JSON.stringify(new URL("../package.json", import.meta.url).href)};
export async function resolve(specifier, context, next) {
  if (/^d3-/.test(specifier)) return next(specifier, { ...context, parentURL: base });
  return next(specifier, context);
}
`),
);

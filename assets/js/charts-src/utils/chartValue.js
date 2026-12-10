/** A value as a number, or null if missing (null, NaN, "", non-numeric). 0 stays 0. */
export function toChartNumber(value) {
  if (typeof value === "number") return Number.isFinite(value) ? value : null;
  // Booleans, bigints and dates plot as numbers, as they did before.
  if (typeof value === "boolean") return value ? 1 : 0;
  if (typeof value === "bigint" || value instanceof Date) {
    const n = Number(value);
    return Number.isFinite(n) ? n : null;
  }
  if (typeof value === "string") {
    if (value.trim() === "") return null;
    const n = Number(value);
    return Number.isFinite(n) ? n : null;
  }
  return null;
}

/** Tooltip text for a missing value. */
export const MISSING_VALUE_LABEL = "No data";

/** Values per row and series, null where missing. */
export function stackInputRows(data, dataKeys) {
  return data.map((row) => dataKeys.map((key) => toChartNumber(row[key])));
}

/** The stack input for `data`: one row per data row, one column per series. */
export function stackValues(data, dataKeys) {
  const rows = stackInputRows(data, dataKeys);
  return {
    values: rows.map((row) => row.map((v) => v ?? 0)),
    drawn: rows.map((row) => row.map((v) => v !== null)),
  };
}

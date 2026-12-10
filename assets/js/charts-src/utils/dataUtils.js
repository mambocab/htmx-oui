const EMPTY = Object.freeze([]);

/** The data, or an empty list if it isn't an array (e.g. null). */
export function toChartData(data) {
  return Array.isArray(data) ? data : EMPTY;
}

/** Series keys from every row, in first-seen order. */
export const getDataKeys = (data, categoryKey) => {
  const keys = new Set();
  for (const row of data) {
    for (const key of Object.keys(row)) {
      if (key !== categoryKey) keys.add(key);
    }
  }
  return Array.from(keys);
};

export const get2dChartConfig = (dataKeys, colors, transformedKeys, icons) => {
  return dataKeys.reduce(
    (config, key, index) => ({
      ...config,
      [key]: {
        label: key,
        icon: icons?.[key],
        color: colors[index],
        transformed: transformedKeys[key],
      },
    }),
    {},
  );
};

export const getLegendItems = (dataKeys, colors, icons) => {
  return dataKeys.map((key, index) => ({
    key,
    label: key,
    color: colors[index] ?? "#000000",
    icon: icons?.[key],
  }));
};

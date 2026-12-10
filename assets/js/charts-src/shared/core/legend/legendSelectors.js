/** Build legend items from the orchestrator's slices. Item key = slice label
 *  (the same key space hiddenSlices/toggleSlice already use). */
export const stackedItemsFromSlices = (slices) =>
  slices.map((s) => ({
    key: s.label,
    label: s.label,
    color: s.color,
    value: s.value,
    ...(s.missing ? { missing: true } : {}),
  }));

export const indexToKey = (slices, index) =>
  index == null ? null : (slices[index]?.label ?? null);

export const keyToIndex = (slices, key) => {
  if (key == null) return null;
  const i = slices.findIndex((s) => s.label === key);
  return i < 0 ? null : i;
};

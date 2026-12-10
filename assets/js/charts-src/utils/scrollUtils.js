const DENSITY_SPACING = {
  compact: 48,
  default: 72,
  spacious: 96,
};
const MIN_SINGLE_POINT_WIDTH = 200;

export const getWidthOfData = (data, containerWidth, groupWidth = getWidthOfGroup()) => {
  if (data.length === 0) {
    return containerWidth;
  }
  const width = data.length * groupWidth;

  if (containerWidth >= width) {
    return containerWidth;
  }

  if (data.length === 1) {
    return Math.max(width, MIN_SINGLE_POINT_WIDTH);
  }

  return width;
};

export const findNearestSnapPosition = (snapPositions, currentScroll, direction) => {
  let currentIndex = 0;
  for (let i = 0; i < snapPositions.length; i++) {
    const snapPosition = snapPositions[i];
    if (snapPosition !== undefined && currentScroll >= snapPosition) {
      currentIndex = i;
    } else {
      break;
    }
  }

  if (direction === "left") {
    return Math.max(0, currentIndex - 1);
  } else {
    return Math.min(snapPositions.length - 1, currentIndex + 1);
  }
};

export function getWidthOfGroup(density = "default") {
  return DENSITY_SPACING[density];
}

export const getSnapPositions = (data, groupWidth = getWidthOfGroup()) => {
  if (data.length === 0) return [0];

  const positions = [0];

  for (let i = 1; i < data.length; i++) {
    positions.push(i * groupWidth);
  }

  return positions;
};

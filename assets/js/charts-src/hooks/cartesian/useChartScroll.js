import React, { useCallback, useEffect, useState } from "../../lib/react.js";

import { findNearestSnapPosition, getSnapPositions } from "../../utils/scrollUtils.js";

export function useChartScroll({ mainContainerRef, data, needsScroll, widthOfGroup }) {
  const [canScrollLeft, setCanScrollLeft] = useState(false);
  const [canScrollRight, setCanScrollRight] = useState(needsScroll);

  useEffect(() => {
    if (!needsScroll) {
      setCanScrollLeft(false);
      setCanScrollRight(false);
      return;
    }
    const el = mainContainerRef.current;
    if (el) {
      setCanScrollLeft(el.scrollLeft > 1);
      setCanScrollRight(el.scrollLeft < el.scrollWidth - el.clientWidth - 1);
    } else {
      setCanScrollRight(true);
    }
  }, [needsScroll, mainContainerRef]);

  const handleScroll = useCallback(() => {
    const el = mainContainerRef.current;
    if (!el) return;
    setCanScrollLeft(el.scrollLeft > 1);
    setCanScrollRight(el.scrollLeft < el.scrollWidth - el.clientWidth - 1);
  }, [mainContainerRef]);

  const scrollTo = useCallback(
    (direction) => {
      const el = mainContainerRef.current;
      if (!el) return;
      const snaps = getSnapPositions(data, widthOfGroup);
      const idx = findNearestSnapPosition(snaps, el.scrollLeft, direction);
      const target = snaps[idx] ?? 0;
      el.scrollTo({ left: target, behavior: "smooth" });
    },
    [data, mainContainerRef, widthOfGroup],
  );

  return {
    canScrollLeft,
    canScrollRight,
    handleScroll,
    scrollTo,
  };
}

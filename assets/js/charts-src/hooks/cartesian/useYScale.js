import { scaleLinear } from "d3-scale";
import { useMemo } from "../../lib/react.js";

import { computeYDomain } from "../../utils/yDomain.js";

export const useYScale = (data, dataKeys, chartInnerHeight, stacked, stackOffset = "sign") => {
  return useMemo(() => {
    return scaleLinear()
      .domain(computeYDomain(data, dataKeys, stacked, stackOffset))
      .range([chartInnerHeight, 0])
      .nice();
  }, [data, dataKeys, stacked, stackOffset, chartInnerHeight]);
};

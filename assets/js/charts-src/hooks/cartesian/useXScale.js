import { scalePoint } from "d3-scale";
import { useMemo } from "../../lib/react.js";

export const useXScale = (data, categoryKey, svgWidth, widthOfGroup) => {
  return useMemo(() => {
    return scalePoint()
      .domain(data.map((d) => String(d[categoryKey])))
      .range([widthOfGroup / 2, svgWidth - widthOfGroup / 2])
      .padding(0);
  }, [data, categoryKey, svgWidth, widthOfGroup]);
};

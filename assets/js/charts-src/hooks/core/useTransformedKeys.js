import { useMemo, useRef } from "../../lib/react.js";

export const useTransformedKeys = (keys) => {
  const nextIdRef = useRef(0);
  const cacheRef = useRef({});

  return useMemo(() => {
    return keys.reduce((acc, key) => {
      if (!cacheRef.current[key]) {
        cacheRef.current[key] = `tk-${nextIdRef.current++}`;
      }
      acc[key] = cacheRef.current[key];
      return acc;
    }, {});
  }, [keys]);
};

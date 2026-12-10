import { createContext, useContext, useMemo } from "../../lib/react.js";
export const PrintContext = createContext(null);
export const usePrintContext = () => {
  const context = useContext(PrintContext);
  return context;
};
export const PrintContextProvider = ({ children }) => {
  const memoizedValue = useMemo(() => ({}), []);
  return <PrintContext.Provider value={memoizedValue}>{children}</PrintContext.Provider>;
};

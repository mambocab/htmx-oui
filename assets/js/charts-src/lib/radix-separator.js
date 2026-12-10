// "@radix-ui/react-separator" Root: a div with data-orientation and role.
import { createElement, forwardRef } from "./runtime.js";

export const Root = forwardRef(function Separator(props, ref) {
  const { decorative, orientation: orientationProp = "horizontal", ...domProps } = props;
  const orientation = orientationProp === "vertical" ? "vertical" : "horizontal";
  const semanticProps = decorative
    ? { role: "none" }
    : {
        "aria-orientation": orientation === "vertical" ? orientation : undefined,
        role: "separator",
      };
  return createElement("div", {
    "data-orientation": orientation,
    ...semanticProps,
    ...domProps,
    ref,
  });
});
export { Root as Separator };

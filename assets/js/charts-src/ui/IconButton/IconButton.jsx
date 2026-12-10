import { Slot, Slottable } from "../../lib/radix-slot.js";
import clsx from "../../lib/clsx.js";
import { forwardRef } from "../../lib/react.js";
const normalIconButtonVariants = {
  primary: "openui-icon-button-primary",
  secondary: "openui-icon-button-secondary",
  tertiary: "openui-icon-button-tertiary",
};
const destructiveIconButtonVariants = {
  primary: "openui-icon-button-destructive-primary",
  secondary: "openui-icon-button-destructive-secondary",
  tertiary: "openui-icon-button-destructive-tertiary",
};
const iconButtonSizes = {
  "3-extra-small": "openui-icon-button-3-extra-small",
  "2-extra-small": "openui-icon-button-2-extra-small",
  "extra-small": "openui-icon-button-extra-small",
  small: "openui-icon-button-small",
  medium: "openui-icon-button-medium",
  large: "openui-icon-button-large",
};
const iconButtonShapes = {
  square: "openui-icon-button-square",
  circle: "openui-icon-button-circle",
};
export const IconButton = forwardRef((props, ref) => {
  const {
    className,
    icon,
    variant = "primary",
    size = "medium",
    shape = "square",
    appearance = "normal",
    asChild = false,
    children,
    ...rest
  } = props;
  const iconButtonVariants =
    appearance === "normal" ? normalIconButtonVariants : destructiveIconButtonVariants;
  const Comp = asChild ? Slot : "button";
  return (
    <Comp
      ref={ref}
      className={clsx(
        "openui-icon-button",
        iconButtonVariants[variant],
        iconButtonSizes[size],
        iconButtonShapes[shape],
        className,
      )}
      {...rest}
    >
      <Slottable>{children}</Slottable>
      {icon && <span className="openui-icon-button-icon">{icon}</span>}
    </Comp>
  );
});
IconButton.displayName = "IconButton";

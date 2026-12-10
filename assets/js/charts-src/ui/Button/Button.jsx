import clsx from "../../lib/clsx.js";
import { forwardRef } from "../../lib/react.js";
const normalVariantMap = {
  primary: "openui-button-base-primary",
  secondary: "openui-button-base-secondary",
  tertiary: "openui-button-base-tertiary",
};
const destructiveVariantMap = {
  primary: "openui-button-base-destructive-primary",
  secondary: "openui-button-base-destructive-secondary",
  tertiary: "openui-button-base-destructive-tertiary",
};
const sizeMap = {
  "extra-small": "openui-button-base-extra-small",
  small: "openui-button-base-small",
  medium: "openui-button-base-medium",
  large: "openui-button-base-large",
};
export const Button = forwardRef(
  (
    {
      children,
      variant = "primary",
      size = "medium",
      iconLeft,
      iconRight,
      className,
      buttonType = "normal",
      ...props
    },
    ref,
  ) => {
    const variantMap = buttonType === "destructive" ? destructiveVariantMap : normalVariantMap;
    return (
      <button
        ref={ref}
        className={clsx("openui-button-base", variantMap[variant], sizeMap[size], className)}
        {...props}
      >
        {iconLeft}
        {children}
        {iconRight}
      </button>
    );
  },
);
Button.displayName = "Button";

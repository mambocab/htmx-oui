import * as RadixSeparator from "../../lib/radix-separator.js";
import clsx from "../../lib/clsx.js";
const Separator = ({ className, ...props }) => {
  return <RadixSeparator.Root className={clsx("openui-separator", className)} {...props} />;
};
export { Separator };

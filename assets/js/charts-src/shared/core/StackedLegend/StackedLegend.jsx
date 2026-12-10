import { useContext } from "../../../lib/react.js";
import {
  LegendStoreContext,
  useLegendEntry,
  useResolvedLegendKey,
} from "../legend/LegendStoreProvider.jsx";
import { StackedLegendView } from "./StackedLegendView.jsx";
export function StackedLegend(props) {
  if (props.items != null) {
    // Standalone / presentational path.
    const { legendKey: _ignored, ...viewProps } = props;
    return <StackedLegendView {...viewProps} />;
  }
  const { legendKey, items: _items, ...rest } = props;
  return <ConnectedStackedLegend legendKey={legendKey} {...rest} />;
}
function ConnectedStackedLegend({ legendKey, ...rest }) {
  const store = useContext(LegendStoreContext);
  const key = useResolvedLegendKey(legendKey);
  const entry = useLegendEntry(key);
  // Degrade gracefully: no key resolvable, no provider, or not yet published.
  if (!key || !entry) return null;
  return (
    <StackedLegendView
      {...rest}
      items={entry.items}
      activeKey={entry.activeKey}
      hiddenKeys={new Set(entry.hiddenKeys)}
      format={rest.format ?? entry.format}
      onItemHover={(k) => store?.getState().setActive(key, k)}
      onItemToggle={(k) => store?.getState().toggle(key, k)}
    />
  );
}

import clsx from "../../../lib/clsx.js";
import { ChevronLeft, ChevronRight } from "../../../lib/lucide.js";
import React from "../../../lib/react.js";
import { IconButton } from "../../../ui/IconButton/index.js";
import { CHART_CLASS_PREFIX } from "../../../utils/constants.js";
export const ScrollButtonsHorizontal = React.memo(
  ({ dataWidth, effectiveWidth, canScrollLeft, canScrollRight, onScrollLeft, onScrollRight }) => {
    if (dataWidth <= effectiveWidth) {
      return null;
    }
    return (
      <div className={`${CHART_CLASS_PREFIX}-chart-horizontal-scroll-buttons-container`}>
        <IconButton
          className={clsx(
            `${CHART_CLASS_PREFIX}-chart-horizontal-scroll-button ${CHART_CLASS_PREFIX}-chart-horizontal-scroll-button--left`,
            {
              [`${CHART_CLASS_PREFIX}-chart-horizontal-scroll-button--disabled`]: !canScrollLeft,
            },
          )}
          icon={<ChevronLeft />}
          variant="secondary"
          onClick={onScrollLeft}
          size="2-extra-small"
          disabled={!canScrollLeft}
        />

        <IconButton
          className={clsx(
            `${CHART_CLASS_PREFIX}-chart-horizontal-scroll-button ${CHART_CLASS_PREFIX}-chart-horizontal-scroll-button--right`,
            {
              [`${CHART_CLASS_PREFIX}-chart-horizontal-scroll-button--disabled`]: !canScrollRight,
            },
          )}
          icon={<ChevronRight />}
          variant="secondary"
          size="2-extra-small"
          onClick={onScrollRight}
          disabled={!canScrollRight}
        />
      </div>
    );
  },
);
ScrollButtonsHorizontal.displayName = "ScrollButtonsHorizontal";

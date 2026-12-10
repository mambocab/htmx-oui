/**
 * The closed contract for the unified cartesian orchestrator return.
 *
 * `useCartesianChartOrchestrator` annotates its return with
 * `CartesianChartOrchestrator`, and `CartesianChartLayout` depends on this
 * interface instead of `ReturnType<typeof useCartesianChartOrchestrator>` (an
 * inferred shape). The payoff is two-fold:
 *   - adding a field to the orchestrator no longer *silently* widens the
 *     layout's accepted props — the layout only sees what the interface declares;
 *   - the closed return annotation makes tsc flag any drift between the
 *     orchestrator and its contract (missing or stray fields).
 *
 * One orchestrator serves both cartesian modes; `layout` is the discriminant.
 * Every slice is always present (scroll fields are inert in fit mode and vice
 * versa) so the layout reads a single flat shape. Field types are pulled from
 * the source hooks via indexed access where they originate there, so the
 * contract stays exact without re-declaring shapes. (The whole return is
 * non-generic: `useChartData` normalizes the category key to a `string`, so
 * nothing here depends on the chart's data type.)
 */

// ── slices ──────────────────────────────────────────────────────────────────

/** Geometry, minus the x-axis slice which `CartesianChartOrchestrator` lifts out. */

/** The x-axis label layout: angle, band height, label width and line cap. */

// ── orchestrator ──────────────────────────────────────────────────────────────

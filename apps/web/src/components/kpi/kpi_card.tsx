import { Link } from '@tanstack/react-router';
import NumberFlow, { useIsSupported } from '@number-flow/react';
import { ArrowRight } from 'lucide-react';
import type { KpiOverviewCard } from '@/schemas/kpi';
import type { KpiBaseSearch } from '@/schemas/search_params';
import {
  buildSparklineSegments,
  computeKpiBarLayout,
  formatTargetThresholdText,
  formatTileSampleCount,
  getDirectionTone,
  isDisplayableDirection,
  KPI_DIRECTION_TEXT_CLASSES,
  KPI_STATUS_BAR_COLORS,
  normalizeDisplayValue,
} from '@/lib/kpi_bar';
import { splitPathAndSearch } from '@/lib/report_urls';
import { GradePill } from '@/components/kpi/grade_pill';
import { Skeleton } from '@/components/ui/skeleton';
import { cn } from '@/lib/utils';

export interface KpiCardProps {
  card: KpiOverviewCard;
  isHighlighted?: boolean;
  persistentSearch?: KpiBaseSearch;
  className?: string;
}

export function KpiCard({
  card,
  isHighlighted = false,
  persistentSearch,
  className,
}: KpiCardProps) {
  const isNumberFlowSupported = useIsSupported();
  const prefersReducedMotion =
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    Boolean(window.matchMedia('(prefers-reduced-motion: reduce)')?.matches);
  const canAnimate = isNumberFlowSupported && !prefersReducedMotion;
  const isNotTracked = card.grade.status === 'not_applicable' && card.value === null;
  const displayValue = normalizeDisplayValue(card.display_value, card.value);
  const sampleCountText = formatTileSampleCount(card.sample_label);
  const targetThresholdText = formatTargetThresholdText(card.target);
  const { fillPercent, targetLeftCss } = computeKpiBarLayout(card.value, {
    ...card.target,
    metric: card.metric,
  });
  const finiteSparkCount = card.sparkline.filter(
    (v) => typeof v === 'number' && Number.isFinite(v),
  ).length;
  const sparkSegments = finiteSparkCount >= 4 ? buildSparklineSegments(card.sparkline) : [];
  const parsedHref = splitPathAndSearch(card.href);
  const mergedSearch = {
    ...persistentSearch,
    ...parsedHref.search,
  };
  const directionTone = getDirectionTone(card.direction_label);
  const canUseNumberFlow = canAnimate && card.value !== null && card.target.unit === 'percent';
  const showComparison =
    !isNotTracked &&
    Boolean(card.comparison_text) &&
    card.comparison_text.trim().toLowerCase() !== card.grade.label.trim().toLowerCase();
  const showDirection = !isNotTracked && isDisplayableDirection(card.direction_label);

  return (
    <article
      data-highlighted={isHighlighted ? 'true' : undefined}
      className={cn(
        'kpi-card group relative flex flex-col justify-between gap-3 rounded-xl border-2 bg-[var(--kpi-bg-card)] p-4 transition-colors hover:border-[var(--kpi-text-muted)]',
        isNotTracked
          ? 'border-dashed border-[var(--kpi-border)] opacity-90'
          : 'border-[var(--kpi-border)]',
        className,
      )}
    >
      <div className="space-y-2.5">
        {/* Title + GradePill */}
        <div className="flex min-h-10 items-start justify-between gap-2">
          <h2 className="min-w-0 text-sm font-semibold leading-snug text-[var(--kpi-text-primary)]">
            {card.title}
          </h2>
          <GradePill grade={card.grade} className="shrink-0" />
        </div>

        {/* Big metric value + Sparkline */}
        <div className="flex items-end justify-between gap-3">
          <div className="min-w-0">
            <div
              aria-label={`${card.title}: ${displayValue}`}
              className={cn(
                'kpi-tabular text-3xl font-bold tracking-tight',
                isNotTracked ? 'text-[var(--kpi-text-muted)]' : 'text-[var(--kpi-text-primary)]',
              )}
            >
              {canUseNumberFlow && card.value !== null ? (
                <NumberFlow value={card.value} suffix="%" format={{ maximumFractionDigits: 1 }} />
              ) : (
                <span>{displayValue}</span>
              )}
            </div>
            {sampleCountText && (
              <p className="mt-0.5 text-xs text-[var(--kpi-text-muted)]">{sampleCountText}</p>
            )}
          </div>

          {sparkSegments.length > 0 && (
            <svg
              aria-hidden="true"
              viewBox="0 0 100 24"
              className="h-6 w-24 shrink-0 overflow-visible"
            >
              {sparkSegments.map((seg, segIdx) => (
                <polyline
                  key={segIdx}
                  fill="none"
                  stroke={isNotTracked ? 'var(--kpi-text-muted)' : 'var(--kpi-chart-desktop)'}
                  strokeWidth={2}
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  points={seg.map((pt) => `${pt.x},${pt.y}`).join(' ')}
                />
              ))}
            </svg>
          )}
        </div>

        {/* Target bar with target marker */}
        {!isNotTracked && (
          <div className="space-y-1.5">
            <div className="flex flex-wrap items-center justify-between gap-1.5 text-xs">
              <span className="kpi-tabular text-[var(--kpi-text-secondary)]">
                Target {targetThresholdText}
              </span>
            </div>

            <div aria-hidden="true" className="relative h-2 w-full rounded bg-[var(--kpi-border)]">
              <div
                className={cn(
                  'h-full rounded transition-all',
                  KPI_STATUS_BAR_COLORS[card.grade.status],
                )}
                style={{ width: `${fillPercent}%` }}
              />
              <span
                className="absolute -top-1 h-4 w-[3px] rounded-xs bg-[var(--kpi-target-marker)]"
                style={{ left: targetLeftCss }}
              />
            </div>

            {card.grade.gap_text && (
              <p className="kpi-tabular text-xs font-medium text-[var(--kpi-text-secondary)]">
                {card.grade.gap_text}
              </p>
            )}
          </div>
        )}

        {isNotTracked &&
          card.grade.gap_text &&
          card.grade.gap_text.trim().toLowerCase() !== card.grade.label.trim().toLowerCase() && (
            <p className="text-xs text-[var(--kpi-text-muted)]">{card.grade.gap_text}</p>
          )}

        {/* Period comparison + direction */}
        {(showComparison || showDirection) && (
          <div className="space-y-0.5 text-xs text-[var(--kpi-text-muted)]">
            {showComparison && <p className="kpi-tabular">{card.comparison_text}</p>}
            {showDirection && (
              <p className={KPI_DIRECTION_TEXT_CLASSES[directionTone]}>{card.direction_label}</p>
            )}
          </div>
        )}
      </div>

      {!isNotTracked && parsedHref.pathname.length > 0 && (
        <div className="border-t border-[var(--kpi-divider)] pt-2.5">
          <Link
            to={parsedHref.pathname}
            search={mergedSearch}
            className="card-link inline-flex items-center gap-1 text-xs font-medium text-[var(--kpi-link)] after:absolute after:inset-0 after:content-[''] group-hover:text-[var(--kpi-link-hover)] group-hover:underline"
          >
            <span>View details</span>
            <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
          </Link>
        </div>
      )}
    </article>
  );
}

/**
 * Loading placeholder for the five-tile KPI card grid, sized like the rendered cards
 * (about 285px stacked on mobile, about 320px in the 5-column row) so the content below
 * doesn't jump when the cards arrive (CLS).
 */
export function KpiCardGridSkeleton({ withRollup = false }: { withRollup?: boolean }) {
  return (
    <div className="space-y-4" data-testid="kpi-card-grid-skeleton">
      {withRollup && <Skeleton className="h-20 w-full rounded-xl sm:h-[51px]" />}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-5">
        {Array.from({ length: 5 }, (_, idx) => (
          <Skeleton key={idx} className="h-[285px] w-full rounded-xl lg:h-[320px]" />
        ))}
      </div>
    </div>
  );
}

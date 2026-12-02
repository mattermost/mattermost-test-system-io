import * as React from 'react';
import type { KpiWindow } from '@/schemas/search_params';
import { Info } from 'lucide-react';
import { Badge } from '@/components/ui/badge';
import { formatPlatformLabel, matchesRepoSlug } from '@/lib/kpi_bar';
import { KpiLayoutContext } from '@/pages/kpi/kpi_layout';
import { cn } from '@/lib/utils';

export { formatPlatformLabel };

export interface RepoFilterOption {
  value: string;
  label: string;
}

export const DEFAULT_KPI_REPOS: ReadonlyArray<RepoFilterOption> = [
  { value: '', label: 'All Repos' },
  { value: 'mattermost/desktop', label: 'Desktop' },
  { value: 'mattermost/mattermost', label: 'Web & Server' },
  { value: 'mattermost/mattermost-mobile', label: 'Mobile' },
];

export const DEFAULT_KPI_WINDOWS: ReadonlyArray<KpiWindow> = ['7d', '30d', '90d', '6m'];

export interface FilterToolbarProps {
  repo: string;
  window: KpiWindow;
  platform?: string;
  lane?: string;
  repos?: ReadonlyArray<RepoFilterOption>;
  windows?: ReadonlyArray<KpiWindow>;
  platforms?: ReadonlyArray<string>;
  lanes?: ReadonlyArray<string>;
  showRepoFilter?: boolean;
  showWindowControl?: boolean;
  showProposedTargetBadge?: boolean;
  onRepoChange: (repo: string) => void;
  onWindowChange: (window: KpiWindow) => void;
  onPlatformChange?: (platform: string) => void;
  onLaneChange?: (lane: string) => void;
  extraControls?: React.ReactNode;
  className?: string;
}

const PROPOSED_TARGET_TOOLTIP =
  'Baseline engineering quality thresholds proposed for these KPIs until team-specific targets are finalized.';

export function FilterToolbar({
  repo,
  window: activeWindow,
  platform = '',
  lane = '',
  repos = DEFAULT_KPI_REPOS,
  windows = DEFAULT_KPI_WINDOWS,
  platforms = [],
  lanes = [],
  showRepoFilter = true,
  showWindowControl,
  showProposedTargetBadge = true,
  onRepoChange,
  onWindowChange,
  onPlatformChange,
  onLaneChange,
  extraControls,
  className,
}: FilterToolbarProps) {
  const tipId = React.useId();
  const [tipOpen, setTipOpen] = React.useState(false);
  const insideKpiLayout = React.useContext(KpiLayoutContext);
  const shouldShowWindow = showWindowControl ?? !insideKpiLayout;

  const sortedPlatforms = React.useMemo(
    () =>
      [...new Set(platforms.map((p) => p.trim()).filter(Boolean))].sort((a, b) =>
        formatPlatformLabel(a).localeCompare(formatPlatformLabel(b)),
      ),
    [platforms],
  );

  const sortedLanes = React.useMemo(
    () =>
      [...new Set(lanes.map((l) => l.trim()).filter(Boolean))].sort((a, b) => a.localeCompare(b)),
    [lanes],
  );

  const hasPlatformSelect = sortedPlatforms.length > 0 && Boolean(onPlatformChange);
  const hasLaneSelect = sortedLanes.length > 0 && Boolean(onLaneChange);
  const hasPrimaryRow =
    showRepoFilter ||
    hasPlatformSelect ||
    hasLaneSelect ||
    showProposedTargetBadge ||
    shouldShowWindow;

  if (!hasPrimaryRow && !extraControls) {
    return null;
  }

  return (
    <search
      aria-label="KPI filters"
      className={cn(
        'flex flex-col gap-2.5 rounded-xl border border-[var(--kpi-border)] bg-[var(--kpi-bg-card)] px-3.5 py-2.5',
        className,
      )}
    >
      {hasPrimaryRow && (
        <div className="flex min-h-10 flex-wrap items-center justify-between gap-2.5">
          <div className="flex flex-wrap items-center gap-2.5">
            {showRepoFilter && (
              <div
                role="group"
                aria-label="Repository filter"
                className="inline-flex flex-wrap items-center gap-1 rounded-lg bg-[var(--kpi-bg-subtle)] p-1"
              >
                {repos.map((opt) => {
                  const isSelected = matchesRepoSlug(repo, opt.value);
                  return (
                    <button
                      key={opt.value || 'all'}
                      type="button"
                      aria-pressed={isSelected}
                      onClick={() => onRepoChange(opt.value)}
                      className={cn(
                        'min-h-8 cursor-pointer rounded-md px-3 py-1 text-xs font-medium transition-colors',
                        isSelected
                          ? 'bg-[var(--kpi-repo-active-bg)] text-[var(--kpi-repo-active-fg)] font-semibold'
                          : 'text-[var(--kpi-text-secondary)] hover:text-[var(--kpi-text-primary)]',
                      )}
                    >
                      {opt.label}
                    </button>
                  );
                })}
              </div>
            )}

            {hasPlatformSelect && onPlatformChange && (
              <select
                aria-label="Filter by platform"
                value={platform}
                onChange={(e) => onPlatformChange(e.target.value)}
                className="min-h-8 cursor-pointer rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] px-2.5 py-1 text-xs text-[var(--kpi-text-primary)]"
              >
                <option value="">All platforms</option>
                {sortedPlatforms.map((p) => (
                  <option key={p} value={p}>
                    {formatPlatformLabel(p)}
                  </option>
                ))}
              </select>
            )}

            {hasLaneSelect && onLaneChange && (
              <select
                aria-label="Filter by lane"
                value={lane}
                onChange={(e) => onLaneChange(e.target.value)}
                className="min-h-8 max-w-52 cursor-pointer rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] px-2.5 py-1 text-xs text-[var(--kpi-text-primary)]"
              >
                <option value="">All lanes</option>
                {sortedLanes.map((l) => (
                  <option key={l} value={l}>
                    {l}
                  </option>
                ))}
              </select>
            )}
          </div>

          {(showProposedTargetBadge || shouldShowWindow) && (
            <div className="ml-auto flex shrink-0 flex-wrap items-center gap-2.5">
              {showProposedTargetBadge && (
                <div className="relative inline-flex items-center gap-1">
                  <Badge variant="outline">Proposed target</Badge>
                  <button
                    type="button"
                    aria-label="About proposed targets"
                    aria-expanded={tipOpen}
                    aria-controls={tipId}
                    title={PROPOSED_TARGET_TOOLTIP}
                    onClick={() => setTipOpen((prev) => !prev)}
                    onKeyDown={(e) => {
                      if (e.key === 'Escape') {
                        setTipOpen(false);
                      }
                    }}
                    onBlur={() => setTipOpen(false)}
                    className="inline-flex min-h-6 min-w-6 cursor-pointer items-center justify-center rounded-full text-[var(--kpi-text-muted)] hover:text-[var(--kpi-text-primary)] focus-visible:outline-2 focus-visible:outline-[var(--kpi-link)]"
                  >
                    <Info className="h-3.5 w-3.5" aria-hidden="true" />
                  </button>
                  <div
                    id={tipId}
                    role="tooltip"
                    hidden={!tipOpen}
                    className="absolute left-0 top-full z-20 mt-1.5 w-64 max-w-[calc(100vw-2rem)] rounded-lg border border-[var(--kpi-border)] bg-[var(--kpi-bg-card)] p-2.5 text-xs text-[var(--kpi-text-secondary)] shadow-md sm:right-0 sm:left-auto"
                  >
                    {PROPOSED_TARGET_TOOLTIP}
                  </div>
                </div>
              )}
              {shouldShowWindow && (
                <div
                  role="group"
                  aria-label="Time window"
                  className="inline-flex items-center gap-1 rounded-lg bg-[var(--kpi-bg-subtle)] p-1"
                >
                  {windows.map((w) => {
                    const isSelected = activeWindow === w;
                    return (
                      <button
                        key={w}
                        type="button"
                        aria-pressed={isSelected}
                        onClick={() => onWindowChange(w)}
                        className={cn(
                          'kpi-tabular min-h-8 cursor-pointer rounded-md px-2.5 py-1 text-xs font-medium transition-colors',
                          isSelected
                            ? 'bg-[var(--kpi-seg-active-bg)] text-[var(--kpi-seg-active-fg)] font-semibold shadow-xs'
                            : 'text-[var(--kpi-text-muted)] hover:text-[var(--kpi-text-primary)]',
                        )}
                      >
                        {w}
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          )}
        </div>
      )}

      {extraControls && (
        <div
          className={cn(
            'flex flex-wrap items-center gap-2.5',
            hasPrimaryRow && 'border-t border-[var(--kpi-divider)] pt-2.5',
          )}
        >
          {extraControls}
        </div>
      )}
    </search>
  );
}

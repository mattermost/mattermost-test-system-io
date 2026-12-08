import { createHash } from 'node:crypto';
import {
  ALLOWED_FAILURE_SORTS,
  ALLOWED_FAILURE_STATES,
  ALLOWED_FLAKY_SORTS,
  ALLOWED_FLAKY_STATES,
  ALLOWED_PLATFORMS,
  ALLOWED_TRIAGE_VERDICTS,
  ALLOWED_WINDOWS,
  FIXTURE_PROFILES,
  NOW_ISO,
  PROPOSED_TARGETS,
  REPOS,
  REPO_LABELS,
  ROUTES,
  type FixtureProfile,
} from './constants.ts';
import type {
  FailuresIndexResponse,
  FalseRedResponse,
  FlakyIndexResponse,
  GroupedRepositoryGroup,
  KeysetPage,
  KPIMetricFailedRunRow,
  KPIMetricLaneRow,
  KPIMetricReasonRow,
  KPIMetricRepoShareRow,
  KPISearchLaneMatch,
  KPISearchPageMatch,
  KPISearchRepoMatch,
  KPISearchSignatureMatch,
  KPISearchTestMatch,
  MetricDetailResponse,
  OverviewResponse,
  RepoDrilldownResponse,
  ReportsGroupedResponse,
  SearchResponse,
  TriageGroupDetailResponse,
  TriageIndexResponse,
} from './contracts.ts';
import { getDataset, makeFilters, okPanel, timeoutPanel, type ProfileDataset } from './datasets.ts';

export interface MockDispatchInput {
  method: string;
  urlPath: string;
  searchParams: URLSearchParams;
  headers?: Record<string, string | undefined>;
  defaultProfile?: FixtureProfile;
}

export interface MockDispatchResult {
  status: number;
  headers: Record<string, string>;
  body: string;
}

const VALID_REPOS = new Set<string>([REPOS.DESKTOP, REPOS.WEB_SERVER, REPOS.MOBILE]);
const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const STATIC_KPI_PAGES: readonly KPISearchPageMatch[] = [
  {
    title: 'KPI Overview',
    description: 'Cross-repository CI reliability scorecard',
    href: ROUTES.KPI_OVERVIEW,
  },
  {
    title: 'Main pass rate',
    description: 'Main branch pass rate & lane breakdown',
    href: ROUTES.KPI_MAIN_PASS,
  },
  {
    title: 'First-try test rate',
    description: 'Tests passing on first attempt',
    href: ROUTES.KPI_FIRST_TRY,
  },
  {
    title: 'PR false-red rate',
    description: 'PRs failing due to non-PR issues',
    href: ROUTES.KPI_FALSE_RED,
  },
  {
    title: 'Flaky tests',
    description: 'Tests flipping between pass and fail on the same commit',
    href: ROUTES.KPI_FLAKY,
  },
  {
    title: 'PR run time',
    description: 'Orchestrated E2E PR wall-clock duration',
    href: ROUTES.KPI_RUN_TIME,
  },
  {
    title: 'AI triage',
    description: 'AI PR triage verdicts and conflicts',
    href: ROUTES.KPI_TRIAGE,
  },
  {
    title: 'Failure patterns',
    description: 'Normalized recurring failure signatures',
    href: ROUTES.KPI_FAILURES,
  },
];

export function resolveProfile(
  searchParams: URLSearchParams,
  headers?: Record<string, string | undefined>,
  fallback: FixtureProfile = 'seeded-90d',
): FixtureProfile {
  const fromHeader = headers?.['x-tsio-fixture-profile']?.trim();
  const fromQuery = searchParams.get('__profile')?.trim();
  const candidate = fromQuery || fromHeader || '';
  if ((FIXTURE_PROFILES as readonly string[]).includes(candidate)) {
    return candidate as FixtureProfile;
  }
  return fallback;
}

type FlakySortKey = (typeof ALLOWED_FLAKY_SORTS)[number];
type FailureSortKey = (typeof ALLOWED_FAILURE_SORTS)[number];

interface ParsedQuery {
  window: string;
  repo: string;
  platform: string;
  lane: string;
  q: string;
  flakyState: 'all' | 'new' | 'ongoing' | 'fixed';
  flakySort: FlakySortKey;
  failureState: 'active' | 'new' | 'rising' | 'dormant' | 'all';
  failureSort: FailureSortKey;
  failureType: string;
  failureToken: string;
  verdict: 'all' | 'unblocked' | 'blocked' | 'needs_review';
  cause: string;
  limit: number;
  offset: number;
  notices: string[];
}

type EndpointKind = 'flaky' | 'failures' | 'triage' | 'generic';

function parseAllowlistedQuery(
  searchParams: URLSearchParams,
  profile: FixtureProfile,
  endpointKind: EndpointKind = 'generic',
): ParsedQuery {
  const notices: string[] = [];

  const defaultWindow = endpointKind === 'flaky' ? '14d' : '30d';
  const rawWindow = searchParams.get('window')?.trim() ?? '';
  let window = defaultWindow;
  if (rawWindow !== '') {
    if ((ALLOWED_WINDOWS as readonly string[]).includes(rawWindow)) {
      window = rawWindow;
    } else {
      notices.push(`Invalid window "${rawWindow}" reset to "${defaultWindow}".`);
    }
  }

  const rawRepo = searchParams.get('repo')?.trim() ?? '';
  let repo = '';
  if (rawRepo !== '' && rawRepo.toLowerCase() !== 'all') {
    if (VALID_REPOS.has(rawRepo)) {
      repo = rawRepo;
    } else {
      notices.push(`Unknown repo "${rawRepo}" reset to all repositories.`);
    }
  }

  const rawPlatform = searchParams.get('platform')?.trim().toLowerCase() ?? '';
  let platform = '';
  if (rawPlatform !== '' && rawPlatform !== 'all') {
    if ((ALLOWED_PLATFORMS as readonly string[]).includes(rawPlatform)) {
      platform = rawPlatform;
    } else {
      notices.push(`Unsupported platform "${rawPlatform}" reset to all platforms.`);
    }
  }

  const lane = searchParams.get('lane')?.trim() ?? '';
  const q = searchParams.get('q')?.trim() ?? '';
  const failureType =
    searchParams.get('error_type')?.trim() ?? searchParams.get('type')?.trim() ?? '';
  const failureToken = searchParams.get('token')?.trim() ?? '';
  const cause = searchParams.get('cause')?.trim() ?? '';

  const rawState = searchParams.get('state')?.trim().toLowerCase() ?? '';
  let flakyState: ParsedQuery['flakyState'] = 'all';
  let failureState: ParsedQuery['failureState'] = 'active';
  if (rawState !== '') {
    if (endpointKind === 'flaky') {
      if ((ALLOWED_FLAKY_STATES as readonly string[]).includes(rawState)) {
        flakyState = rawState as ParsedQuery['flakyState'];
      } else {
        notices.push(`Invalid state "${rawState}" reset to "all".`);
      }
    } else if (endpointKind === 'failures') {
      if ((ALLOWED_FAILURE_STATES as readonly string[]).includes(rawState)) {
        failureState = rawState as ParsedQuery['failureState'];
      } else {
        notices.push(`Invalid state "${rawState}" reset to "active".`);
      }
    } else {
      const inFlaky = (ALLOWED_FLAKY_STATES as readonly string[]).includes(rawState);
      const inFailure = (ALLOWED_FAILURE_STATES as readonly string[]).includes(rawState);
      if (inFlaky) flakyState = rawState as ParsedQuery['flakyState'];
      if (inFailure) failureState = rawState as ParsedQuery['failureState'];
      if (!inFlaky && !inFailure) {
        notices.push(`Invalid state "${rawState}" reset to default.`);
      }
    }
  }

  const rawSort = searchParams.get('sort')?.trim().toLowerCase() ?? '';
  let flakySort: FlakySortKey = 'impact_desc';
  let failureSort: FailureSortKey = 'occurrences_desc';
  if (rawSort !== '') {
    if (endpointKind === 'flaky') {
      if ((ALLOWED_FLAKY_SORTS as readonly string[]).includes(rawSort)) {
        flakySort = rawSort as FlakySortKey;
      } else {
        notices.push(`Invalid sort "${rawSort}" reset to "impact_desc".`);
      }
    } else if (endpointKind === 'failures') {
      if ((ALLOWED_FAILURE_SORTS as readonly string[]).includes(rawSort)) {
        failureSort = rawSort as FailureSortKey;
      } else {
        notices.push(`Invalid sort "${rawSort}" reset to "occurrences_desc".`);
      }
    } else {
      const inFlaky = (ALLOWED_FLAKY_SORTS as readonly string[]).includes(rawSort);
      const inFailure = (ALLOWED_FAILURE_SORTS as readonly string[]).includes(rawSort);
      if (inFlaky) flakySort = rawSort as FlakySortKey;
      if (inFailure) failureSort = rawSort as FailureSortKey;
      if (!inFlaky && !inFailure) {
        notices.push(`Invalid sort "${rawSort}" reset to default.`);
      }
    }
  }

  const rawVerdict = searchParams.get('verdict')?.trim().toLowerCase() ?? '';
  let verdict: ParsedQuery['verdict'] = 'all';
  if (rawVerdict !== '') {
    if ((ALLOWED_TRIAGE_VERDICTS as readonly string[]).includes(rawVerdict)) {
      verdict = rawVerdict as ParsedQuery['verdict'];
    } else {
      notices.push(`Invalid verdict "${rawVerdict}" reset to "all".`);
    }
  }

  const rawLimit = searchParams.get('limit')?.trim() ?? '';
  let limit = 25;
  if (rawLimit !== '') {
    const parsed = Number.parseInt(rawLimit, 10);
    if (!Number.isFinite(parsed) || parsed < 1) {
      notices.push(`Invalid limit "${rawLimit}" reset to 25.`);
    } else if (parsed > 100) {
      limit = 100;
      notices.push(`Limit ${parsed} clamped to maximum 100.`);
    } else {
      limit = parsed;
    }
  }

  const rawCursor = searchParams.get('cursor')?.trim() ?? '';
  let offset = 0;
  if (rawCursor !== '') {
    const decoded = decodeCursor(rawCursor);
    if (decoded === null) {
      notices.push(`Invalid cursor "${rawCursor}" reset to first page.`);
    } else {
      offset = decoded;
    }
  }

  if (profile === 'bad-params' && notices.length === 0) {
    notices.push('Invalid query parameters were reset to safe defaults.');
  }

  return {
    window,
    repo,
    platform,
    lane,
    q,
    flakyState,
    flakySort,
    failureState,
    failureSort,
    failureType,
    failureToken,
    verdict,
    cause,
    limit,
    offset,
    notices,
  };
}

function encodeCursor(offset: number): string {
  return Buffer.from(`offset:${offset}`, 'utf8').toString('base64url');
}

function decodeCursor(cursor: string): number | null {
  try {
    const raw =
      Buffer.from(cursor, 'utf8').length > 0
        ? Buffer.from(cursor, 'base64url').toString('utf8')
        : '';
    if (!raw.startsWith('offset:')) return null;
    const n = Number.parseInt(raw.slice('offset:'.length), 10);
    if (!Number.isFinite(n) || n < 0) return null;
    return n;
  } catch {
    return null;
  }
}

function paginateKeyset<T>(items: T[], offset: number, limit: number): KeysetPage<T> {
  const safeOffset = Math.max(0, Math.min(offset, items.length));
  const slice = items.slice(safeOffset, safeOffset + limit);
  const nextOffset = safeOffset + slice.length;
  const hasNext = nextOffset < items.length;
  const prevOffset = Math.max(0, safeOffset - limit);
  return {
    items: slice,
    next_cursor: hasNext ? encodeCursor(nextOffset) : null,
    prev_cursor: safeOffset > 0 ? encodeCursor(prevOffset) : null,
    has_next: hasNext,
    total_count: items.length,
  };
}

function jsonResponse(
  payload: unknown,
  reqHeaders?: Record<string, string | undefined>,
  status = 200,
): MockDispatchResult {
  const body = JSON.stringify(payload);
  const etag = `"${createHash('sha256').update(body).digest('hex').slice(0, 16)}"`;
  const ifNoneMatch =
    reqHeaders?.['if-none-match']?.trim() ?? reqHeaders?.['If-None-Match']?.trim() ?? '';

  const baseHeaders: Record<string, string> = {
    'content-type': 'application/json; charset=utf-8',
    'cache-control': 'public, max-age=60, stale-while-revalidate=60',
    etag,
  };

  if (status === 200 && ifNoneMatch !== '' && ifNoneMatch === etag) {
    return { status: 304, headers: baseHeaders, body: '' };
  }

  return { status, headers: baseHeaders, body };
}

type WeeklyTrendsData = NonNullable<OverviewResponse['weekly_trends']['data']>;

function windowToDays(win: string, fallback = 30): number {
  return win === '7d'
    ? 7
    : win === '14d'
      ? 14
      : win === '30d'
        ? 30
        : win === '90d'
          ? 90
          : win === '6m'
            ? 180
            : fallback;
}

// Mirror BuildUTCMondayWeeks(curFrom, curTo): keep weeks from the UTC Monday on/before NOW - (days - 1).
function weeklyTrendsForWindow(panel: WeeklyTrendsData, window: string): WeeklyTrendsData {
  if (!panel) return panel; // panel-timeout profiles carry data: null at runtime
  const days = windowToDays(window);
  const from = new Date(Date.parse(NOW_ISO) - (days - 1) * 86_400_000);
  from.setUTCDate(from.getUTCDate() - ((from.getUTCDay() + 6) % 7));
  const cutoff = from.toISOString().slice(0, 10);
  const keep = <T extends { week_start: string }>(pts: T[]): T[] =>
    pts.filter((p) => p.week_start >= cutoff);
  return {
    overall: keep(panel.overall),
    by_repo: panel.by_repo.map((r) => ({ ...r, series: keep(r.series) })),
  };
}

function buildOverviewResponse(
  ds: ProfileDataset,
  pq: ParsedQuery,
  profile: FixtureProfile,
): OverviewResponse {
  const base = ds.overview;
  const filters = makeFilters({
    repo: pq.repo,
    platform: pq.platform,
    lane: pq.lane,
    window: pq.window,
  });

  const weeklyTrendsPanel =
    profile === 'panel-timeout'
      ? timeoutPanel<NonNullable<OverviewResponse['weekly_trends']['data']>>('weekly_trends')
      : okPanel(weeklyTrendsForWindow(base.weekly_trends.data!, pq.window));

  const scorecardData = base.scorecard.data;
  const filteredScorecard =
    scorecardData && pq.repo
      ? { repos: scorecardData.repos.filter((r) => r.repository === pq.repo) }
      : scorecardData;

  const topFailuresData = base.top_failures.data;
  const filteredTopFailures =
    topFailuresData && pq.repo
      ? {
          ...topFailuresData,
          items: topFailuresData.items.filter((item) => {
            const sig = ds.signatures.find((s) => s.signature_id === item.signature_id);
            return sig ? sig.repositories.includes(pq.repo) : true;
          }),
        }
      : topFailuresData;

  const topFlakyData = base.top_flaky.data;
  const filteredTopFlaky =
    topFlakyData && pq.repo
      ? {
          ...topFlakyData,
          items: topFlakyData.items.filter((item) => item.repository === pq.repo),
        }
      : topFlakyData;

  const cardsData = base.cards.data;
  const filteredCardsPanel =
    cardsData && (pq.repo === REPOS.DESKTOP || pq.repo === REPOS.MOBILE)
      ? (() => {
          const cards = cardsData.cards.map((c) =>
            c.metric === 'pr_run_time_p50_ms'
              ? {
                  ...c,
                  value: null,
                  prior_value: null,
                  display_value: '—',
                  comparison_text: 'Not orchestrated yet',
                  direction_label: 'No data',
                  grade: {
                    ...c.grade,
                    status: 'not_applicable' as const,
                    label: 'Not tracked',
                    gap_text: '',
                    value: null,
                  },
                  sample_size: 0,
                  sample_label: '0 runs',
                  subtext: 'Upload-only repository',
                }
              : c,
          );
          return okPanel({
            cards,
            health_rollup: {
              ...cardsData.health_rollup,
              on_track: cards.filter((c) => c.grade.status === 'on_track').length,
              at_risk: cards.filter((c) => c.grade.status === 'at_risk').length,
              off_track: cards.filter((c) => c.grade.status === 'off_track').length,
              not_applicable: cards.filter((c) => c.grade.status === 'not_applicable').length,
            },
          });
        })()
      : base.cards;

  if (profile === 'panel-timeout') {
    return {
      ...base,
      filters,
      notices: pq.notices,
      degraded: true,
      cards: filteredCardsPanel,
      weekly_trends: weeklyTrendsPanel,
      top_failures: timeoutPanel('top_failures'),
    };
  }

  return {
    ...base,
    filters,
    notices: pq.notices,
    cards: filteredCardsPanel,
    weekly_trends: weeklyTrendsPanel,
    scorecard: okPanel(filteredScorecard ?? { repos: [] }),
    top_failures: okPanel(
      filteredTopFailures ?? { items: [], total_count: 0, href: ROUTES.KPI_FAILURES },
    ),
    top_flaky: okPanel(filteredTopFlaky ?? { items: [], total_count: 0, href: ROUTES.KPI_FLAKY }),
  };
}

function buildMetricDetailResponse(
  ds: ProfileDataset,
  metricKey: 'main_pass_rate' | 'first_try_test_rate' | 'pr_run_time_p50_ms',
  pq: ParsedQuery,
  profile: FixtureProfile,
): MetricDetailResponse {
  const filters = makeFilters({
    repo: pq.repo,
    platform: pq.platform,
    lane: pq.lane,
    window: pq.window,
  });

  const slug =
    metricKey === 'main_pass_rate'
      ? 'main-pass'
      : metricKey === 'first_try_test_rate'
        ? 'first-try'
        : 'run-time';

  const definitions: Record<typeof metricKey, string> = {
    main_pass_rate:
      'Percentage of completed scheduled and main-branch test runs that passed all test cases (after retries) over the selected window.',
    first_try_test_rate: 'Percentage of executed test cases passing on attempt 1 without retry.',
    pr_run_time_p50_ms:
      'Median (p50) wall-clock duration in milliseconds for orchestrated E2E PR runs.',
  };

  const baseCard = (ds.overview.cards.data?.cards ?? []).find((c) => c.metric === metricKey);
  const scorecardRepos = ds.overview.scorecard.data?.repos ?? [];

  const lanes: KPIMetricLaneRow[] = ds.lanes
    .filter((l) => !pq.repo || l.repository === pq.repo)
    .filter((l) =>
      metricKey === 'pr_run_time_p50_ms' ? l.stage === 'pr' && l.is_orchestrated : true,
    )
    .filter((l) => (metricKey === 'main_pass_rate' ? l.stage === 'main' : true))
    .sort((a, b) => (metricKey === 'pr_run_time_p50_ms' ? (b.value ?? -1) - (a.value ?? -1) : 0));

  const shareRows: KPIMetricRepoShareRow[] = scorecardRepos.map((r) => {
    const repoLanes = ds.lanes.filter(
      (l) =>
        l.repository === r.repository &&
        (metricKey === 'main_pass_rate' ? l.stage === 'main' : true),
    );
    const failed = repoLanes.reduce((sum, l) => sum + l.failed_count, 0);
    const total = repoLanes.reduce((sum, l) => sum + l.runs_count, 0);
    return {
      repository: r.repository,
      display_name: r.display_name,
      count: failed,
      total,
      share_percent: 0,
    };
  });
  const totalFailedCount = shareRows.reduce((s, r) => s + r.count, 0);
  for (const row of shareRows) {
    row.share_percent =
      totalFailedCount > 0 ? Math.round((row.count / totalFailedCount) * 1000) / 10 : 0;
  }

  const topReasons: KPIMetricReasonRow[] = ds.signatures
    .filter((s) => !pq.repo || s.repositories.includes(pq.repo))
    .slice(0, 5)
    .map((s) => ({
      signature_id: s.signature_id,
      category: s.category ?? 'Assertion Error',
      category_class: s.category_class ?? 'assertion',
      short_summary: s.short_summary ?? s.normalized_message,
      occurrence_count: s.occurrence_count,
      group_count: s.group_count,
      href: `${ROUTES.KPI_FAILURES}/${s.signature_id}`,
    }));

  const failedRuns: KPIMetricFailedRunRow[] = ds.reports
    .filter((r) => !pq.repo || r.repository === pq.repo)
    .filter((r) =>
      metricKey === 'pr_run_time_p50_ms'
        ? (r.entry.test_stats?.duration_ms ?? 0) > 0 && r.repository === REPOS.WEB_SERVER
        : (r.entry.test_stats?.failed ?? 0) > 0,
    )
    .map((r) => ({
      report_group_id: r.entry.report_id,
      repository: r.repository,
      display_name: REPO_LABELS[r.repository] ?? r.repository,
      lane: r.entry.name,
      stage: r.entry.stage ?? 'main',
      branch: r.entry.branch,
      commit_sha: r.entry.commit,
      short_sha: r.entry.short_sha,
      gh_pr_number: r.entry.gh_pr_number ?? null,
      created_at: r.entry.created_at,
      run_url: r.entry.url_path,
      tests_failed: r.entry.test_stats?.failed ?? 0,
      tests_total: r.entry.test_stats?.total ?? 0,
      duration_ms: r.entry.test_stats?.duration_ms ?? null,
    }));

  const fallbackTarget = PROPOSED_TARGETS[metricKey]!;

  return {
    computed_at: NOW_ISO,
    metric: metricKey,
    slug,
    filters,
    sample_size: baseCard?.sample_size ?? 0,
    notices: pq.notices,
    degraded: profile === 'panel-timeout',
    hero: okPanel(
      baseCard
        ? {
            metric: baseCard.metric,
            slug: baseCard.slug,
            title: baseCard.title,
            definition: definitions[metricKey],
            value: baseCard.value,
            prior_value: baseCard.prior_value,
            display_value: baseCard.display_value,
            comparison_text: baseCard.comparison_text,
            direction_label: baseCard.direction_label,
            target: baseCard.target,
            target_label: baseCard.target_label,
            grade: baseCard.grade,
            sample_size: baseCard.sample_size,
            sample_label: baseCard.sample_label,
          }
        : {
            metric: metricKey,
            slug,
            title: metricKey,
            definition: definitions[metricKey],
            value: null,
            prior_value: null,
            display_value: '—',
            comparison_text: 'No baseline data yet',
            direction_label: 'Higher is better',
            target: fallbackTarget,
            target_label: 'Proposed target',
            grade: {
              status: 'not_applicable',
              label: 'No data',
              gap_text: 'No runs in window',
              value: null,
              target: fallbackTarget.threshold,
              direction: fallbackTarget.direction,
            },
            sample_size: 0,
            sample_label: '0 runs',
          },
    ),
    weekly_trend: okPanel(weeklyTrendsForWindow(ds.overview.weekly_trends.data!, pq.window)),
    failure_share_by_repo: okPanel(shareRows),
    lanes:
      profile === 'panel-timeout'
        ? timeoutPanel('lanes')
        : okPanel({
            items: lanes,
            perfect_lanes_count: lanes.filter((l) => l.is_perfect).length,
            total_lanes_count: lanes.length,
          }),
    top_reasons: okPanel(topReasons),
    failed_runs: okPanel(failedRuns),
  };
}

function buildRepoDrilldownResponse(
  ds: ProfileDataset,
  repoSlug: string,
  pq: ParsedQuery,
  profile: FixtureProfile,
): RepoDrilldownResponse {
  const known = VALID_REPOS.has(repoSlug);
  const effectiveRepo = known ? repoSlug : '';
  const notices = [...pq.notices];
  if (!known) {
    notices.push(`unknown repo "${repoSlug}"; showing fallback summary`);
  }

  const displayName = known ? (REPO_LABELS[effectiveRepo] ?? effectiveRepo) : 'All repositories';
  const isOrchestrated = effectiveRepo === REPOS.WEB_SERVER;
  const isMobile = effectiveRepo === REPOS.MOBILE;
  const filters = makeFilters({
    repo: effectiveRepo,
    platform: pq.platform,
    lane: pq.lane,
    window: pq.window,
  });

  const baseCards = ds.overview.cards.data?.cards ?? [];
  const tiles = baseCards.map((c) => {
    if (c.metric === 'pr_run_time_p50_ms' && effectiveRepo !== '' && !isOrchestrated) {
      return {
        ...c,
        value: null,
        display_value: '—',
        comparison_text: 'Not orchestrated yet',
        grade: {
          status: 'not_applicable' as const,
          label: 'Not tracked',
          gap_text: 'Not orchestrated yet',
          value: null,
          target: c.target.threshold,
          direction: c.target.direction,
        },
        subtext: 'Upload-only repository',
      };
    }
    return c;
  });

  const filteredLanes = ds.lanes.filter((l) => {
    if (effectiveRepo && l.repository !== effectiveRepo) return false;
    if (pq.platform) {
      const plat = pq.platform.toLowerCase();
      if (plat === 'ios' && !l.lane.includes('ios')) return false;
      if (plat === 'android' && !l.lane.includes('android')) return false;
    }
    return true;
  });
  const filteredFailures = (ds.overview.top_failures.data?.items ?? []).filter((item) => {
    if (!effectiveRepo) return true;
    const sig = ds.signatures.find((s) => s.signature_id === item.signature_id);
    return sig ? sig.repositories.includes(effectiveRepo) : true;
  });
  const filteredFlaky = (ds.overview.top_flaky.data?.items ?? []).filter(
    (item) => !effectiveRepo || item.repository === effectiveRepo,
  );
  const repoSampleSize = filteredLanes.reduce((sum, l) => sum + l.runs_count, 0);
  const mainRuns = filteredLanes
    .filter((l) => l.stage === 'main')
    .reduce((sum, l) => sum + l.runs_count, 0);
  const prRuns = filteredLanes
    .filter((l) => l.stage === 'pr')
    .reduce((sum, l) => sum + l.runs_count, 0);

  return {
    computed_at: NOW_ISO,
    repository: effectiveRepo,
    filters,
    sample_size: repoSampleSize,
    notices,
    degraded: profile === 'panel-timeout',
    header: okPanel({
      repository: effectiveRepo,
      display_name: displayName,
      tracking_mode: isOrchestrated ? 'orchestrated' : 'upload_only',
      is_orchestrated: isOrchestrated,
      available_platforms: isMobile ? ['android', 'ios'] : ['web'],
      main_runs_count: mainRuns,
      pr_runs_count: prRuns,
      total_runs_count: repoSampleSize,
    }),
    tiles: okPanel(tiles),
    weekly_trends: okPanel(weeklyTrendsForWindow(ds.overview.weekly_trends.data!, pq.window)),
    platform_comparison: okPanel(
      isMobile && ds.profile !== 'empty-db'
        ? [
            {
              platform: 'android',
              runs_count: 4,
              main_pass_rate: {
                status: 'off_track',
                label: 'Off track',
                gap_text: '70 pts below target',
                value: 25,
                target: 95,
                direction: 'gte',
              },
              first_try_test_rate: {
                status: 'off_track',
                label: 'Off track',
                gap_text: '4.5 pts below target',
                value: 94.5,
                target: 99,
                direction: 'gte',
              },
              pr_false_red_rate: {
                status: 'off_track',
                label: 'Off track',
                gap_text: '3.3 pts above target',
                value: 8.3,
                target: 5,
                direction: 'lte',
              },
              flaky_test_rate: {
                status: 'off_track',
                label: 'Off track',
                gap_text: '1.3 pts above target',
                value: 2.8,
                target: 1.5,
                direction: 'lte',
              },
            },
            {
              platform: 'ios',
              runs_count: 3,
              main_pass_rate: {
                status: 'off_track',
                label: 'Off track',
                gap_text: '61.7 pts below target',
                value: 33.3,
                target: 95,
                direction: 'gte',
              },
              first_try_test_rate: {
                status: 'off_track',
                label: 'Off track',
                gap_text: '3.2 pts below target',
                value: 95.8,
                target: 99,
                direction: 'gte',
              },
              pr_false_red_rate: {
                status: 'on_track',
                label: 'On track',
                gap_text: 'At 5% target',
                value: 5.0,
                target: 5,
                direction: 'lte',
              },
              flaky_test_rate: {
                status: 'off_track',
                label: 'Off track',
                gap_text: '0.4 pts above target',
                value: 1.9,
                target: 1.5,
                direction: 'lte',
              },
            },
          ]
        : [],
    ),
    lanes:
      profile === 'panel-timeout'
        ? timeoutPanel('lanes')
        : okPanel({
            items: filteredLanes,
            perfect_lanes_count: filteredLanes.filter((l) => l.is_perfect).length,
            total_lanes_count: filteredLanes.length,
          }),
    top_failures: okPanel({
      items: filteredFailures.slice(0, 5),
      total_count: filteredFailures.length,
      href: effectiveRepo
        ? `${ROUTES.KPI_FAILURES}?repo=${encodeURIComponent(effectiveRepo)}`
        : ROUTES.KPI_FAILURES,
    }),
    top_flaky: okPanel({
      items: filteredFlaky.slice(0, 5),
      total_count: filteredFlaky.length,
      href: effectiveRepo
        ? `${ROUTES.KPI_FLAKY}?repo=${encodeURIComponent(effectiveRepo)}`
        : ROUTES.KPI_FLAKY,
    }),
  };
}

function safeDecodeURIComponent(raw: string): string | null {
  try {
    return decodeURIComponent(raw);
  } catch {
    return null;
  }
}

function buildFalseRedResponse(ds: ProfileDataset, pq: ParsedQuery): FalseRedResponse {
  const byRepo = ds.falseRedByRepo.filter((r) => !pq.repo || r.repository === pq.repo);
  let runs = [...ds.falseRedRuns];
  if (pq.repo) runs = runs.filter((r) => r.repository === pq.repo);
  if (pq.platform) runs = runs.filter((r) => (r.platform ?? 'web') === pq.platform);
  if (pq.cause) runs = runs.filter((r) => r.reason === pq.cause || r.cause === pq.cause);

  const settled = runs.filter((r) => r.settled);
  const useRepoPopulation = !pq.platform && !pq.cause && byRepo.length > 0;
  const settledRedLanes = useRepoPopulation
    ? byRepo.reduce((sum, r) => sum + r.settled_red_lanes, 0)
    : settled.length;
  const falseRedCount = useRepoPopulation
    ? byRepo.reduce((sum, r) => sum + r.settled_false_red_lanes, 0)
    : settled.filter((r) => r.reason !== 'other').length;
  const unsettledRedLanes = useRepoPopulation
    ? byRepo.reduce((sum, r) => sum + r.unsettled_red_lanes, 0)
    : ds.unsettledRedLanes;
  const wentGreen = useRepoPopulation
    ? byRepo.reduce((sum, r) => sum + r.went_green_on_rerun, 0)
    : settled.filter((r) => r.reason === 'went_green_on_rerun').length;
  const failingElsewhere = useRepoPopulation
    ? byRepo.reduce((sum, r) => sum + r.failing_elsewhere, 0)
    : settled.filter((r) => r.reason === 'failing_elsewhere').length;
  const other = useRepoPopulation
    ? byRepo.reduce((sum, r) => sum + r.other, 0)
    : settled.filter((r) => r.reason === 'other').length;
  const stillRedLanes = useRepoPopulation
    ? failingElsewhere + other
    : runs.filter((r) => r.still_red).length;
  const falseRedRate =
    settledRedLanes > 0 ? Math.round((falseRedCount / settledRedLanes) * 1000) / 10 : null;
  const target = PROPOSED_TARGETS.pr_false_red_rate!;

  const reasonMix = {
    went_green_on_rerun: wentGreen,
    failing_elsewhere: failingElsewhere,
    other,
    total: settledRedLanes,
  };

  return {
    computed_at: NOW_ISO,
    filters: makeFilters({
      repo: pq.repo,
      platform: pq.platform,
      lane: pq.lane,
      window: pq.window,
    }),
    cause_filter: pq.cause,
    window_days: windowToDays(pq.window),
    settled_after_hours: 24,
    is_lower_bound: true,
    rate_qualifier: 'lower bound',
    sample_size: useRepoPopulation ? settledRedLanes + unsettledRedLanes : runs.length,
    notices: pq.notices,
    hero: {
      grade:
        falseRedRate === null
          ? {
              status: 'not_applicable',
              label: 'No data',
              gap_text: 'No settled red PR runs in window',
              value: null,
              target: target.threshold,
              direction: target.direction,
            }
          : {
              status: falseRedRate <= target.threshold ? 'on_track' : 'off_track',
              label: falseRedRate <= target.threshold ? 'On track' : 'Off track',
              gap_text:
                falseRedRate <= target.threshold
                  ? `${(target.threshold - falseRedRate).toFixed(1)} pts better than target`
                  : `${(falseRedRate - target.threshold).toFixed(1)} pts above 5% target`,
              value: falseRedRate,
              target: target.threshold,
              direction: target.direction,
            },
      false_red_rate: falseRedRate,
      prior_false_red_rate: ds.profile === 'seeded-90d' ? 24.0 : null,
      comparison_text:
        ds.profile === 'seeded-90d'
          ? '+2.5 pts vs prior period (lower bound)'
          : 'Insufficient prior data',
      direction_label: 'Lower is better',
      target_label: 'Proposed target: <= 5%',
      settled_red_lanes: settledRedLanes,
      settled_false_red_lanes: falseRedCount,
      unsettled_red_lanes: unsettledRedLanes,
      still_red_lanes: stillRedLanes,
      definition:
        'Share of settled (>24h) red PR E2E lanes that went green on rerun of the same commit (lower bound).',
    },
    by_repo: byRepo,
    attribution: ds.falseRedAttribution,
    reason_mix: reasonMix,
    false_reds: paginateKeyset(runs, pq.offset, pq.limit),
    tests_behind_false_reds: ds.falseRedTestsBehind.filter(
      (t) => !pq.repo || t.repository === pq.repo,
    ),
    unsettled_red_lanes: ds.unsettledRedLanes,
    lane_coverage: ds.laneCoverage,
  };
}

function buildFlakyResponse(ds: ProfileDataset, pq: ParsedQuery): FlakyIndexResponse {
  let items = [...ds.flakyTests];
  if (pq.repo) items = items.filter((t) => t.repository === pq.repo);
  if (pq.platform) items = items.filter((t) => (t.platform ?? 'web') === pq.platform);
  if (pq.flakyState !== 'all') items = items.filter((t) => t.state === pq.flakyState);
  if (pq.q) {
    const qLower = pq.q.toLowerCase();
    items = items.filter(
      (t) =>
        t.full_title.toLowerCase().includes(qLower) ||
        t.file.toLowerCase().includes(qLower) ||
        t.test_key.toLowerCase().includes(qLower),
    );
  }

  switch (pq.flakySort) {
    case 'flake_rate_desc':
      items.sort((a, b) => b.flake_rate - a.flake_rate);
      break;
    case 'last_flaky_desc':
      items.sort((a, b) => Date.parse(b.last_flaky_at) - Date.parse(a.last_flaky_at));
      break;
    case 'name_asc':
      items.sort((a, b) => a.full_title.localeCompare(b.full_title));
      break;
    case 'flaky_commits_desc':
      items.sort((a, b) => b.flaky_commit_count - a.flaky_commit_count);
      break;
    case 'total_runs_desc':
      items.sort((a, b) => b.total_runs - a.total_runs);
      break;
    case 'impact_desc':
    default:
      items.sort((a, b) => (b.impact_score ?? 0) - (a.impact_score ?? 0));
      break;
  }

  const allTests = ds.flakyTests.filter((t) => !pq.repo || t.repository === pq.repo);
  const newCount = allTests.filter((t) => t.state === 'new').length;
  const ongoingCount = allTests.filter((t) => t.state === 'ongoing').length;
  const fixedCount = allTests.filter((t) => t.state === 'fixed').length;
  const flakyCard = (ds.overview.cards.data?.cards ?? []).find(
    (c) => c.metric === 'flaky_test_rate',
  );
  const appCounts = Object.values(REPOS).map((repo) => ({
    app: REPO_LABELS[repo] ?? repo,
    count: allTests.filter((t) => t.repository === repo && t.state !== 'fixed').length,
    prior_count: ds.profile === 'seeded-90d' ? 1 : null,
    delta: ds.profile === 'seeded-90d' ? 0 : null,
  }));

  return {
    computed_at: NOW_ISO,
    filters: makeFilters({
      repo: pq.repo,
      platform: pq.platform,
      lane: pq.lane,
      window: pq.window,
      sort: pq.flakySort,
    }),
    state_filter: pq.flakyState,
    ...(pq.q ? { search_query: pq.q } : {}),
    window_days: windowToDays(pq.window, 14),
    min_flaky_commits: 2,
    sample_size: allTests.length,
    notices: pq.notices,
    summary: {
      flaky_rate: flakyCard?.grade ?? {
        status: 'not_applicable',
        label: 'No data',
        gap_text: 'No runs in window',
        value: null,
        target: 1.5,
        direction: 'lte',
      },
      flaky_count: newCount + ongoingCount,
      total_tested: ds.profile === 'empty-db' ? 0 : ds.profile === 'single-run' ? 3 : 200,
      prior_flaky_rate: flakyCard?.prior_value ?? null,
      comparison_text: flakyCard?.comparison_text ?? 'No baseline data yet',
      direction_label: 'Lower is better',
      target_label: 'Proposed target: <= 1.5%',
      new_count: newCount,
      ongoing_count: ongoingCount,
      fixed_count: fixedCount,
      all_count: allTests.length,
    },
    by_app: appCounts,
    lane_coverage: ds.laneCoverage,
    weekly_series: weeklyTrendsForWindow(ds.overview.weekly_trends.data!, pq.window)?.overall ?? [],
    page: paginateKeyset(items, pq.offset, pq.limit),
  };
}

function buildTriageResponse(ds: ProfileDataset, pq: ParsedQuery): TriageIndexResponse {
  let verdicts = [...ds.verdicts];
  if (pq.repo) verdicts = verdicts.filter((v) => v.repository === pq.repo);
  if (pq.verdict !== 'all') {
    if (pq.verdict === 'needs_review') {
      verdicts = verdicts.filter((v) => v.needs_review);
    } else {
      verdicts = verdicts.filter((v) => v.outcome === pq.verdict);
    }
  }

  const below70 = ds.verdicts.filter((v) => v.confidence !== null && v.confidence < 0.7).length;
  const mid7085 = ds.verdicts.filter(
    (v) => v.confidence !== null && v.confidence >= 0.7 && v.confidence <= 0.85,
  ).length;
  const above85 = ds.verdicts.filter((v) => v.confidence !== null && v.confidence > 0.85).length;
  const unscored = ds.verdicts.filter((v) => v.confidence === null).length;

  const triagePanel = ds.overview.triage_summary.data;
  const reusedCount = ds.verdicts.filter((v) => v.reused).length;

  return {
    computed_at: NOW_ISO,
    filters: makeFilters({
      repo: pq.repo,
      platform: pq.platform,
      lane: pq.lane,
      window: pq.window,
    }),
    verdict_filter: pq.verdict,
    sample_size: verdicts.length,
    notices: pq.notices,
    summary: {
      total_verdicts: triagePanel?.total_verdicts ?? ds.verdicts.length,
      triaged_prs: triagePanel?.triaged_prs ?? 0,
      unblocked_count: triagePanel?.unblocked_count ?? 0,
      blocked_count: triagePanel?.blocked_count ?? 0,
      needs_review_count: triagePanel?.needs_review_count ?? 0,
      conflict_count: triagePanel?.conflict_count ?? ds.triageConflicts.length,
      reused_count: reusedCount,
      reuse_rate: triagePanel?.reuse_rate ?? null,
      overturn_rate: {
        tracked: false,
        label: 'Not tracked yet',
        description: 'Manual human overturn tracking is not yet recorded.',
      },
    },
    conflicts: ds.triageConflicts.filter((c) => !pq.repo || c.repository === pq.repo),
    weekly_counts: ds.triageWeeklyCounts,
    confidence_distribution: {
      below_70: below70,
      mid_70_85: mid7085,
      above_85: above85,
      unscored,
    },
    unblock_reasons: triagePanel?.unblock_reasons ?? [],
    block_reasons: triagePanel?.block_reasons ?? [],
    page: paginateKeyset(verdicts, pq.offset, pq.limit),
  };
}

function buildFailuresResponse(ds: ProfileDataset, pq: ParsedQuery): FailuresIndexResponse {
  let items = [...ds.signatures];
  if (pq.repo) items = items.filter((s) => s.repositories.includes(pq.repo));

  if (pq.failureState === 'active') {
    items = items.filter((s) => s.state === 'Active' || s.state === 'Resurfaced');
  } else if (pq.failureState === 'dormant') {
    items = items.filter((s) => s.state === 'Quiet' || s.state === 'Not enough runs');
  } else if (pq.failureState === 'new') {
    items = items.filter((s) => s.trend_direction === 'New');
  } else if (pq.failureState === 'rising') {
    items = items.filter((s) => s.trend_direction === 'Rising');
  }

  if (pq.failureType) {
    const tLower = pq.failureType.toLowerCase();
    items = items.filter((s) => (s.category ?? '').toLowerCase() === tLower);
  }
  if (pq.failureToken) {
    const tok = pq.failureToken.toLowerCase();
    items = items.filter(
      (s) =>
        s.normalized_message.toLowerCase().includes(tok) ||
        (s.top_frame ?? '').toLowerCase().includes(tok) ||
        (s.short_summary ?? '').toLowerCase().includes(tok),
    );
  }
  if (pq.q) {
    const qLower = pq.q.toLowerCase();
    items = items.filter(
      (s) =>
        s.normalized_message.toLowerCase().includes(qLower) ||
        (s.error_class ?? '').toLowerCase().includes(qLower) ||
        (s.short_summary ?? '').toLowerCase().includes(qLower),
    );
  }

  switch (pq.failureSort) {
    case 'rate_desc':
      items.sort((a, b) => (b.rate_per_1k ?? 0) - (a.rate_per_1k ?? 0));
      break;
    case 'trend_desc':
      items.sort((a, b) => (b.delta_rate_per_1k ?? -999) - (a.delta_rate_per_1k ?? -999));
      break;
    case 'last_seen_desc':
      items.sort((a, b) => Date.parse(b.last_seen_at) - Date.parse(a.last_seen_at));
      break;
    case 'name_asc':
      items.sort((a, b) => a.normalized_message.localeCompare(b.normalized_message));
      break;
    case 'occurrences_desc':
    case 'count_desc':
    default:
      items.sort((a, b) => b.occurrence_count - a.occurrence_count);
      break;
  }

  const allSigs = ds.signatures;
  return {
    computed_at: NOW_ISO,
    filters: makeFilters({
      repo: pq.repo,
      platform: pq.platform,
      lane: pq.lane,
      window: pq.window,
      sort: pq.failureSort,
    }),
    state_filter: pq.failureState,
    ...(pq.failureType ? { error_type_filter: pq.failureType } : {}),
    ...(pq.failureToken ? { token_filter: pq.failureToken } : {}),
    ...(pq.q ? { search_query: pq.q } : {}),
    window_days: windowToDays(pq.window),
    sample_size: items.length,
    notices: pq.notices,
    summary: {
      total_signatures: allSigs.length,
      active_count: allSigs.filter((s) => s.state === 'Active').length,
      resurfaced_count: allSigs.filter((s) => s.state === 'Resurfaced').length,
      quiet_count: allSigs.filter((s) => s.state === 'Quiet').length,
      not_enough_runs_count: allSigs.filter((s) => s.state === 'Not enough runs').length,
      dormant_count: allSigs.filter((s) => s.state === 'Quiet' || s.state === 'Not enough runs')
        .length,
      new_count: allSigs.filter((s) => s.trend_direction === 'New').length,
      rising_count: allSigs.filter((s) => s.trend_direction === 'Rising').length,
      history_too_short: false,
      total_occurrences: allSigs.reduce((sum, s) => sum + s.occurrence_count, 0),
      triaged_count: allSigs.filter((s) => s.latest_verdict_label !== null).length,
    },
    shared_root_causes: ds.sharedRootCauses,
    error_type_chips: ds.errorTypeChips,
    lane_coverage: ds.laneCoverage,
    page: paginateKeyset(items, pq.offset, pq.limit),
  };
}

function buildSearchResponse(
  ds: ProfileDataset,
  pq: ParsedQuery,
  searchParams: URLSearchParams,
): SearchResponse {
  const notices = [...pq.notices];
  const rawLimitStr = searchParams.get('limit')?.trim() ?? '';
  let searchLimit = 5;
  if (rawLimitStr !== '') {
    const parsed = Number.parseInt(rawLimitStr, 10);
    if (!Number.isFinite(parsed) || parsed < 1) {
      searchLimit = 5;
    } else if (parsed > 10) {
      searchLimit = 10;
      notices.push('Search limit clamped to maximum 10.');
    } else {
      searchLimit = parsed;
    }
  }

  const qLower = pq.q.toLowerCase();
  const pages = STATIC_KPI_PAGES.filter(
    (p) =>
      !qLower ||
      p.title.toLowerCase().includes(qLower) ||
      p.description.toLowerCase().includes(qLower),
  ).slice(0, searchLimit);

  if (!qLower) {
    return {
      computed_at: NOW_ISO,
      query: pq.q,
      limit: searchLimit,
      notices,
      pages,
      repos: [],
      lanes: [],
      tests: [],
      failure_signatures: [],
    };
  }

  const repos: KPISearchRepoMatch[] = Object.values(REPOS)
    .filter((repo) => {
      const label = REPO_LABELS[repo] ?? repo;
      return label.toLowerCase().includes(qLower) || repo.toLowerCase().includes(qLower);
    })
    .slice(0, searchLimit)
    .map((repo) => ({
      repository: repo,
      display_name: REPO_LABELS[repo] ?? repo,
      href: `/kpi/repos/${encodeURIComponent(repo)}`,
    }));

  const lanes: KPISearchLaneMatch[] = [];
  const seenLanes = new Set<string>();
  for (const l of ds.lanes) {
    const key = `${l.repository}:${l.lane}`;
    if (!seenLanes.has(key) && l.lane.toLowerCase().includes(qLower)) {
      seenLanes.add(key);
      lanes.push({
        repository: l.repository,
        display_name: l.display_name,
        lane: l.lane,
        href: `/kpi/repos/${encodeURIComponent(l.repository)}?lane=${encodeURIComponent(l.lane)}`,
      });
    }
    if (lanes.length >= searchLimit) break;
  }

  const tests: KPISearchTestMatch[] = ds.flakyTests
    .filter(
      (t) =>
        t.full_title.toLowerCase().includes(qLower) ||
        t.file.toLowerCase().includes(qLower) ||
        t.test_key.toLowerCase().includes(qLower) ||
        (t.zephyr_key ?? '').toLowerCase().includes(qLower),
    )
    .slice(0, searchLimit)
    .map((t) => ({
      test_id: t.test_id,
      full_title: t.full_title,
      file: t.file,
      repository: t.repository,
      zephyr_key: t.zephyr_key,
      href: `${ROUTES.KPI_TESTS}/${t.test_id}`,
    }));

  const failureSignatures: KPISearchSignatureMatch[] = ds.signatures
    .filter(
      (s) =>
        s.normalized_message.toLowerCase().includes(qLower) ||
        (s.short_summary ?? '').toLowerCase().includes(qLower) ||
        (s.error_class ?? '').toLowerCase().includes(qLower),
    )
    .slice(0, searchLimit)
    .map((s) => ({
      signature_id: s.signature_id,
      category: s.category ?? 'Assertion Error',
      short_summary: s.short_summary ?? s.normalized_message,
      href: `${ROUTES.KPI_FAILURES}/${s.signature_id}`,
    }));

  return {
    computed_at: NOW_ISO,
    query: pq.q,
    limit: searchLimit,
    notices,
    pages,
    repos,
    lanes,
    tests,
    failure_signatures: failureSignatures,
  };
}

function buildReportsGrouped(
  ds: ProfileDataset,
  searchParams: URLSearchParams,
): ReportsGroupedResponse {
  const notices: string[] = [];
  const repository = searchParams.get('repository')?.trim() ?? '';
  const branchFilter = searchParams.get('branch_filter')?.trim() ?? '';
  const event = searchParams.get('event')?.trim() ?? '';
  const status = searchParams.get('status')?.trim() ?? '';
  const cause = searchParams.get('cause')?.trim() ?? '';
  const limitRaw = Number.parseInt(searchParams.get('limit') ?? '50', 10);
  const offsetRaw = Number.parseInt(searchParams.get('offset') ?? '0', 10);
  const limit = Number.isFinite(limitRaw) && limitRaw > 0 ? Math.min(limitRaw, 100) : 50;
  const offset = Number.isFinite(offsetRaw) && offsetRaw >= 0 ? offsetRaw : 0;

  let records = [...ds.reports];
  if (repository) {
    records = records.filter((r) => r.repository === repository);
  }
  if (branchFilter) {
    const stripRef = (b: string) => b.replace(/^refs\/(?:heads|tags)\//, '');
    if (
      branchFilter === 'branch:main-master' ||
      branchFilter === 'branch:main' ||
      branchFilter === 'branch:master'
    ) {
      records = records.filter((r) => {
        const bare = stripRef(r.entry.branch);
        return bare === 'main' || bare === 'master';
      });
    } else if (branchFilter === 'kind:release') {
      records = records.filter((r) => /^release-/i.test(stripRef(r.entry.branch)));
    } else if (branchFilter === 'kind:pr') {
      records = records.filter(
        (r) =>
          r.entry.stage === 'pr' ||
          (r.entry.gh_pr_number ?? 0) > 0 ||
          /^pr-\d+$/i.test(stripRef(r.entry.branch)),
      );
    } else if (branchFilter.startsWith('branch:')) {
      const target = branchFilter.slice('branch:'.length).trim();
      if (target) {
        records = records.filter((r) => stripRef(r.entry.branch) === target);
      }
    }
  }
  if (event) {
    const ev = event.toLowerCase();
    const normalizedEvent =
      ev === 'pull_request' || ev === 'pull_request_target' || ev === 'merge_group'
        ? 'pr'
        : ev === 'master'
          ? 'main'
          : ev;
    if (
      normalizedEvent === 'main' ||
      normalizedEvent === 'pr' ||
      normalizedEvent === 'release' ||
      normalizedEvent === 'nightly' ||
      normalizedEvent === 'manual' ||
      normalizedEvent === 'other'
    ) {
      records = records.filter((r) => r.entry.stage === normalizedEvent);
    } else {
      notices.push(`Unknown event filter "${event}" ignored.`);
    }
  }
  if (status) {
    if (
      status === 'passed' ||
      status === 'failed' ||
      status === 'flaky' ||
      status === 'in_progress'
    ) {
      const isInProg = (e: ProfileDataset['reports'][number]['entry']) =>
        e.status === 'in_progress';
      const isFail = (e: ProfileDataset['reports'][number]['entry']) =>
        !isInProg(e) &&
        (e.status === 'incomplete' || e.status === 'failed' || (e.test_stats?.failed ?? 0) > 0);
      records = records.filter((r) => {
        if (status === 'in_progress') return isInProg(r.entry);
        if (status === 'failed') return isFail(r.entry);
        if (status === 'flaky') {
          return !isInProg(r.entry) && !isFail(r.entry) && (r.entry.test_stats?.flaky ?? 0) > 0;
        }
        return !isInProg(r.entry) && !isFail(r.entry);
      });
    } else {
      notices.push(`Unknown status filter "${status}" ignored.`);
    }
  }
  if (cause) {
    if (cause === 'flaky_rerun' || cause === 'shared_or_main' || cause === 'pr_specific') {
      records = records.filter((r) => r.cause === cause);
    } else {
      notices.push(`Unknown cause filter "${cause}" ignored.`);
    }
  }

  const sliced = records.slice(offset, offset + limit);
  const groupMap = new Map<string, GroupedRepositoryGroup>();
  for (const rec of sliced) {
    let grp = groupMap.get(rec.repository);
    if (!grp) {
      grp = {
        repository: rec.repository,
        repository_name: REPO_LABELS[rec.repository] ?? rec.repository,
        latest_run_at: rec.entry.created_at,
        runs: [],
      };
      groupMap.set(rec.repository, grp);
    }
    grp.runs.push(rec.entry);
    if (Date.parse(rec.entry.created_at) > Date.parse(grp.latest_run_at)) {
      grp.latest_run_at = rec.entry.created_at;
    }
  }

  return {
    total: records.length,
    limit,
    offset,
    notices,
    groups: [...groupMap.values()],
  };
}

export function dispatchMockRequest(input: MockDispatchInput): MockDispatchResult | null {
  const { urlPath, searchParams, headers, defaultProfile } = input;
  const profile = resolveProfile(searchParams, headers, defaultProfile ?? 'seeded-90d');

  if (urlPath === ROUTES.KPI_PRS_LEGACY || urlPath === `${ROUTES.KPI_PRS_LEGACY}/`) {
    const qs = new URLSearchParams(searchParams);
    qs.delete('__profile');
    const qsStr = qs.toString();
    const location = qsStr ? `${ROUTES.KPI_FALSE_RED}?${qsStr}` : ROUTES.KPI_FALSE_RED;
    return {
      status: 301,
      headers: {
        location,
        'cache-control': 'no-store',
        'set-cookie': 'tsio_kpi_from=prs; Path=/; Max-Age=60; SameSite=Lax',
      },
      body: '',
    };
  }

  if (urlPath === '/health' || urlPath === '/ready') {
    return jsonResponse({ status: 'ok', mode: 'mock', profile, now: NOW_ISO }, headers);
  }

  if (urlPath === '/api/v1/config') {
    return jsonResponse(
      {
        upload_timeout_ms: 3_600_000,
        search_min_length: 3,
        html_view_enabled: true,
        kpi_enabled: true,
      },
      headers,
    );
  }

  if (urlPath === '/api/v1/info') {
    return jsonResponse(
      {
        version: 'mock-e2e',
        environment: 'e2e-mock',
        repo_url: 'https://github.com/mattermost/mattermost-test-system-io',
      },
      headers,
    );
  }

  const endpointKind: EndpointKind =
    urlPath === '/api/v1/kpi/flaky'
      ? 'flaky'
      : urlPath === '/api/v1/kpi/failures' || urlPath.startsWith('/api/v1/kpi/failures/')
        ? 'failures'
        : urlPath === '/api/v1/kpi/triage' || urlPath.startsWith('/api/v1/kpi/triage/')
          ? 'triage'
          : 'generic';

  const ds = getDataset(profile);

  if (urlPath === '/api/v1/reports/repositories') {
    const repos = [...new Set(ds.reports.map((r) => r.repository))].sort();
    return jsonResponse(
      {
        repositories: repos.map((repository) => ({
          repository,
          repository_name: REPO_LABELS[repository] ?? repository,
        })),
      },
      headers,
    );
  }

  if (urlPath === '/api/v1/reports/branch-filters') {
    const repository = searchParams.get('repository')?.trim() ?? '';
    if (!repository) {
      return jsonResponse({ options: [] }, headers);
    }
    return jsonResponse(
      {
        options: [
          { value: 'branch:main-master', label: 'main' },
          { value: 'kind:release', label: 'release' },
          { value: 'kind:pr', label: 'pr' },
        ],
      },
      headers,
    );
  }

  const pq = parseAllowlistedQuery(searchParams, profile, endpointKind);

  if (urlPath === '/api/v1/reports/grouped') {
    return jsonResponse(buildReportsGrouped(ds, searchParams), headers);
  }

  if (urlPath === '/api/v1/reports/consolidated') {
    return jsonResponse(
      {
        filters: {
          repository: searchParams.get('repository') ?? REPOS.WEB_SERVER,
          branch: searchParams.get('branch') ?? 'main',
          commit: searchParams.get('commit') ?? 'deadbeef',
          name: searchParams.get('name') ?? 'playwright-full',
        },
        overall_status: 'passed',
        total_specs: 0,
        passed: 0,
        failed: 0,
        skipped: 0,
        flaky: 0,
        contributing_reports: [],
        latest_commit_sha: 'deadbeef',
        latest_run_attempt: 1,
        available_run_attempts: [1],
        specs: [],
      },
      headers,
    );
  }

  if (urlPath.startsWith('/api/v1/reports/')) {
    const rest = urlPath.slice('/api/v1/reports/'.length);
    const parts = rest.split('/');
    const groupId = safeDecodeURIComponent(parts[0] ?? '');
    if (groupId === null) {
      return jsonResponse(
        { error: 'BAD_REQUEST', message: 'Invalid report group ID' },
        headers,
        400,
      );
    }
    if (parts[1] === 'suites' || parts[1] === 'cases') {
      return jsonResponse({ suites: [], reports: [] }, headers);
    }
    if (parts.length === 1 && groupId) {
      const matched = ds.reports.find((r) => r.entry.report_id === groupId);
      if (!matched) {
        return jsonResponse(
          { error: 'NOT_FOUND', message: 'Report group not found' },
          headers,
          404,
        );
      }
      return jsonResponse(
        {
          id: matched.entry.report_id,
          name: matched.entry.name,
          framework: matched.entry.framework,
          status: matched.entry.status,
          repository: matched.repository,
          branch: matched.entry.branch,
          commit: matched.entry.commit,
          gh_run_id: matched.entry.gh_run_id,
          gh_pr_number: matched.entry.gh_pr_number ?? null,
          gh_run_attempt: matched.entry.gh_run_attempt ?? '1',
          test_stats: matched.entry.test_stats,
          created_at: matched.entry.created_at,
          updated_at: matched.entry.created_at,
          reports: [],
        },
        headers,
      );
    }
  }

  if (urlPath === '/api/v1/kpi/overview') {
    return jsonResponse(buildOverviewResponse(ds, pq, profile), headers);
  }

  if (urlPath.startsWith('/api/v1/kpi/repos/')) {
    const rawRepo = safeDecodeURIComponent(urlPath.slice('/api/v1/kpi/repos/'.length));
    if (rawRepo === null) {
      return jsonResponse(
        { error: 'BAD_REQUEST', message: 'Invalid repository path' },
        headers,
        400,
      );
    }
    return jsonResponse(buildRepoDrilldownResponse(ds, rawRepo, pq, profile), headers);
  }

  if (
    urlPath === '/api/v1/kpi/main-pass' ||
    urlPath === '/api/v1/kpi/metrics/main-pass' ||
    urlPath === '/api/v1/kpi/metrics/main_pass_rate'
  ) {
    return jsonResponse(buildMetricDetailResponse(ds, 'main_pass_rate', pq, profile), headers);
  }

  if (
    urlPath === '/api/v1/kpi/first-try' ||
    urlPath === '/api/v1/kpi/metrics/first-try' ||
    urlPath === '/api/v1/kpi/metrics/first_try_test_rate'
  ) {
    return jsonResponse(buildMetricDetailResponse(ds, 'first_try_test_rate', pq, profile), headers);
  }

  if (
    urlPath === '/api/v1/kpi/run-time' ||
    urlPath === '/api/v1/kpi/metrics/run-time' ||
    urlPath === '/api/v1/kpi/metrics/pr_run_time_p50_ms'
  ) {
    return jsonResponse(buildMetricDetailResponse(ds, 'pr_run_time_p50_ms', pq, profile), headers);
  }

  if (urlPath === '/api/v1/kpi/false-red') {
    return jsonResponse(buildFalseRedResponse(ds, pq), headers);
  }

  if (urlPath === '/api/v1/kpi/flaky') {
    return jsonResponse(buildFlakyResponse(ds, pq), headers);
  }

  if (urlPath.startsWith('/api/v1/kpi/tests/')) {
    const testId = safeDecodeURIComponent(urlPath.slice('/api/v1/kpi/tests/'.length));
    if (testId === null || !UUID_RE.test(testId)) {
      return jsonResponse({ error: 'BAD_REQUEST', message: 'Invalid test ID' }, headers, 400);
    }
    const detail = ds.testDetails[testId];
    if (!detail) {
      return jsonResponse({ error: 'NOT_FOUND', message: 'Test not found' }, headers, 404);
    }
    return jsonResponse(
      {
        ...detail,
        filters: makeFilters({
          repo: detail.repository,
          platform: pq.platform,
          lane: pq.lane,
          window: pq.window,
        }),
        notices: pq.notices,
      },
      headers,
    );
  }

  if (urlPath === '/api/v1/kpi/triage') {
    return jsonResponse(buildTriageResponse(ds, pq), headers);
  }

  if (urlPath.startsWith('/api/v1/kpi/triage/')) {
    const groupId = safeDecodeURIComponent(urlPath.slice('/api/v1/kpi/triage/'.length));
    if (groupId === null || !UUID_RE.test(groupId)) {
      return jsonResponse(
        { error: 'BAD_REQUEST', message: 'Invalid report group ID' },
        headers,
        400,
      );
    }
    const verdicts = ds.verdicts.filter((v) => v.report_group_id === groupId);
    const reportRow = ds.reports.find((r) => r.entry.report_id === groupId);
    const reportRec = reportRow?.entry;
    if (verdicts.length === 0 && !reportRec) {
      return jsonResponse(
        { error: 'NOT_FOUND', message: 'Triage report group not found' },
        headers,
        404,
      );
    }
    const primary = verdicts[0];
    const resp: TriageGroupDetailResponse = {
      report_group_id: groupId,
      repository: reportRow?.repository ?? primary?.repository ?? REPOS.WEB_SERVER,
      branch: reportRec?.branch ?? `pr-${primary?.pr_number ?? 40217}`,
      commit_sha: reportRec?.commit ?? primary?.commit_sha ?? '',
      lane: reportRec?.name ?? primary?.lane ?? 'playwright-full',
      framework: reportRec?.framework ?? 'playwright',
      stage: reportRec?.stage ?? 'pr',
      status: reportRec?.status ?? 'failed',
      gh_run_id: reportRec?.gh_run_id ?? 'run-40217',
      gh_run_attempt: reportRec?.gh_run_attempt ?? '1',
      pr_number: reportRec?.gh_pr_number ?? primary?.pr_number ?? null,
      run_url: reportRec?.url_path ?? primary?.run_url ?? `/reports/g/${groupId}`,
      triage_url:
        primary?.triage_url ?? `https://github.com/mattermost/mattermost/actions/runs/9040217`,
      triage_summary:
        ds.triageSummaries[groupId] ??
        (primary ? ds.triageSummaries[primary.id] : undefined) ??
        primary?.summary ??
        'No summary recorded.',
      created_at: reportRec?.created_at ?? primary?.created_at ?? NOW_ISO,
      verdicts,
      computed_at: NOW_ISO,
    };
    return jsonResponse(resp, headers);
  }

  if (urlPath === '/api/v1/kpi/failures') {
    return jsonResponse(buildFailuresResponse(ds, pq), headers);
  }

  if (urlPath.startsWith('/api/v1/kpi/failures/')) {
    const sigId = safeDecodeURIComponent(urlPath.slice('/api/v1/kpi/failures/'.length));
    if (sigId === null || !UUID_RE.test(sigId)) {
      return jsonResponse({ error: 'BAD_REQUEST', message: 'Invalid signature ID' }, headers, 400);
    }
    const detail = ds.signatureDetails[sigId];
    if (!detail) {
      return jsonResponse(
        { error: 'NOT_FOUND', message: 'Failure signature not found' },
        headers,
        404,
      );
    }
    return jsonResponse(
      {
        ...detail,
        filters: makeFilters({
          repo: detail.filters.repo,
          platform: pq.platform,
          lane: pq.lane,
          window: pq.window,
        }),
        notices: pq.notices,
      },
      headers,
    );
  }

  if (urlPath === '/api/v1/kpi/search') {
    return jsonResponse(buildSearchResponse(ds, pq, searchParams), headers);
  }

  return null;
}

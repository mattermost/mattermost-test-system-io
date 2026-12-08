import { act, fireEvent, render, renderHook, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { Breadcrumbs } from '@/components/kpi/breadcrumbs';
import { CursorPaginationBar, useCursorPagination } from '@/components/kpi/cursor_pagination_bar';
import { DataFreshness } from '@/components/kpi/data_freshness';
import { FilterToolbar } from '@/components/kpi/filter_toolbar';
import { GradePill } from '@/components/kpi/grade_pill';
import { KpiCard } from '@/components/kpi/kpi_card';
import { TopFailuresCard, WorstFirstLanesCard } from '@/components/kpi/kpi_action_panels';
import { LazyTrendChart } from '@/components/kpi/lazy_trend_chart';
import { computeNicePercentAxis } from '@/components/kpi/trend_chart_inner';
import { NoticeBanner } from '@/components/kpi/notice_banner';
import { PanelBoundary } from '@/components/kpi/panel_boundary';
import { SafeTriageMarkdown } from '@/components/kpi/safe_triage_markdown';
import { ScreenshotGallery } from '@/components/ui/screenshot-gallery';
import { renderWithTestRouter } from '@/test_utils/router';
import type { KpiOverviewCard } from '@/schemas/kpi';
import { MAX_CURSOR_LEN } from '@/schemas/search_params';

function ThrowingChild(): React.ReactNode {
  throw new Error('Unexpected panel crash');
}

function makeCard(overrides: Partial<KpiOverviewCard> = {}): KpiOverviewCard {
  return {
    metric: 'main_pass_rate',
    slug: 'main-pass',
    title: 'Main pass rate',
    value: 68,
    prior_value: 61,
    display_value: '68%',
    comparison_text: 'Oct 61% → Nov 68%',
    direction_label: 'Improving',
    target: {
      metric: 'main_pass_rate',
      repository: '*',
      direction: 'gte',
      threshold: 95,
      unit: 'percent',
      min_sample_size: 10,
      label: 'Proposed target',
      effective_from: '2026-01-01T00:00:00Z',
    },
    target_label: '≥ 95%',
    grade: {
      status: 'off_track',
      label: 'Off track',
      gap_text: '27 pp below target',
      value: 68,
      target: 95,
      direction: 'gte',
    },
    sample_size: 10,
    sample_label: '60% (6 of 10 runs)',
    sparkline: [61, 64, null, 68],
    href: '/kpi/main-pass',
    ...overrides,
  };
}

describe('KPI primitives', () => {
  it('PanelBoundary isolates render errors and panel timeouts with retry', () => {
    const spy = vi.spyOn(console, 'error').mockImplementation(() => {});
    const onRetry = vi.fn();

    render(
      <div>
        <PanelBoundary title="Broken panel" onRetry={onRetry}>
          <ThrowingChild />
        </PanelBoundary>
        <PanelBoundary
          title="Timed out panel"
          error={{ code: 'TIMEOUT', message: 'Timed out after 3s', timed_out: true }}
          onRetry={onRetry}
        >
          <div>Hidden</div>
        </PanelBoundary>
        <PanelBoundary title="Healthy sibling">
          <div>Sibling stays interactive</div>
        </PanelBoundary>
      </div>,
    );

    expect(screen.getByText(/Broken panel: Section unavailable/i)).toBeInTheDocument();
    expect(screen.getByText(/Timed out panel: Section query timed out/i)).toBeInTheDocument();
    expect(screen.getByText('Sibling stays interactive')).toBeInTheDocument();

    const retryButtons = screen.getAllByRole('button', { name: /Retry/i });
    expect(retryButtons.length).toBeGreaterThan(0);
    if (retryButtons[0]) {
      fireEvent.click(retryButtons[0]);
    }
    expect(onRetry).toHaveBeenCalledTimes(1);
    spy.mockRestore();
  });

  it('GradePill renders non-color word + aria-hidden icon for all states', () => {
    const { container } = render(
      <div>
        <GradePill status="on_track" label="On track" />
        <GradePill status="at_risk" label="At risk" />
        <GradePill status="off_track" label="Off track" />
        <GradePill status="new" label="New" />
        <GradePill status="not_applicable" label="Too few runs" />
      </div>,
    );

    expect(screen.getByText('On track')).toBeInTheDocument();
    expect(screen.getByText('At risk')).toBeInTheDocument();
    expect(screen.getByText('Off track')).toBeInTheDocument();
    expect(screen.getByText('New')).toBeInTheDocument();
    expect(screen.getByText('Too few runs')).toBeInTheDocument();
    expect(container.querySelectorAll('svg[aria-hidden="true"]').length).toBe(5);
  });

  it('DataFreshness formats UTC HH:MM with sample count and window, or names the empty window', () => {
    const { rerender } = render(
      <DataFreshness
        computedAt="2026-12-01T09:42:00Z"
        sampleSize={28}
        sampleUnit="runs"
        windowValue="30d"
      />,
    );
    expect(screen.getByText('Data as of 09:42 UTC · 28 runs · last 30 days')).toBeInTheDocument();

    // M1: data exists outside the window, so an empty window is not "No data yet".
    rerender(<DataFreshness computedAt="2026-12-01T09:42:00Z" sampleSize={0} windowValue="7d" />);
    expect(
      screen.getByText('Data as of 09:42 UTC · No runs in the last 7 days'),
    ).toBeInTheDocument();
    expect(screen.queryByText(/No data yet/)).not.toBeInTheDocument();
  });

  it('Breadcrumbs omits KPIs and marks final segment with aria-current="page"', async () => {
    const kpisOnly = await renderWithTestRouter(
      <Breadcrumbs items={[{ label: 'KPIs', to: '/kpi', search: { window: '30d' } }]} />,
    );
    expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).toBeNull();
    kpisOnly.unmount();

    await renderWithTestRouter(
      <Breadcrumbs
        items={[
          { label: 'KPIs', to: '/kpi', search: { window: '30d' } },
          { label: 'Flaky tests', to: '/kpi/flaky' },
          { label: 'Login smoke test' },
        ]}
      />,
    );

    const nav = screen.getByRole('navigation', { name: 'Breadcrumb' });
    expect(nav).not.toHaveTextContent('KPIs');
    expect(nav.querySelector('a[href^="/kpi"]')).toHaveTextContent('Flaky tests');
    const current = screen.getByText('Login smoke test');
    expect(current).toHaveAttribute('aria-current', 'page');
  });

  it('Breadcrumbs never marks ancestor links with aria-current="page" on sub-pages or query-filtered /kpi', async () => {
    const subPage = await renderWithTestRouter(
      <Breadcrumbs
        items={[{ label: 'KPIs', to: '/kpi', search: { window: '30d' } }, { label: 'Flaky tests' }]}
      />,
      { initialEntry: '/kpi/flaky?window=30d', routePath: '/kpi/flaky' },
    );

    const subNav = screen.getByRole('navigation', { name: 'Breadcrumb' });
    expect(subNav.querySelectorAll('[aria-current="page"]')).toHaveLength(1);
    for (const anchor of Array.from(subNav.querySelectorAll('a'))) {
      expect(anchor).not.toHaveAttribute('aria-current');
    }
    expect(screen.getByText('Flaky tests')).toHaveAttribute('aria-current', 'page');
    subPage.unmount();

    await renderWithTestRouter(
      <Breadcrumbs
        items={[
          { label: 'KPIs', to: '/kpi', search: { repo: undefined, window: '30d' } },
          { label: 'Mobile' },
        ]}
      />,
      { initialEntry: '/kpi?repo=mattermost%2Fmattermost-mobile&window=30d', routePath: '/kpi' },
    );

    const repoNav = screen.getByRole('navigation', { name: 'Breadcrumb' });
    expect(repoNav.querySelectorAll('[aria-current="page"]')).toHaveLength(1);
    for (const anchor of Array.from(repoNav.querySelectorAll('a'))) {
      expect(anchor).not.toHaveAttribute('aria-current');
    }
    expect(screen.getByText('Mobile')).toHaveAttribute('aria-current', 'page');
  });

  it('FilterToolbar invokes repo and window callbacks and shows Proposed target', () => {
    const onRepoChange = vi.fn();
    const onWindowChange = vi.fn();

    render(
      <FilterToolbar
        repo=""
        window="30d"
        onRepoChange={onRepoChange}
        onWindowChange={onWindowChange}
      />,
    );

    expect(screen.getByText('Proposed target')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Desktop' }));
    expect(onRepoChange).toHaveBeenCalledWith('mattermost/desktop');
    fireEvent.click(screen.getByRole('button', { name: '90d' }));
    expect(onWindowChange).toHaveBeenCalledWith('90d');
  });

  it('FilterToolbar highlights active repo pill for both short and canonical owner/repo slugs', () => {
    const noop = vi.fn();
    const { rerender } = render(
      <FilterToolbar
        repo="mattermost/mattermost"
        window="30d"
        onRepoChange={noop}
        onWindowChange={noop}
      />,
    );
    expect(screen.getByRole('button', { name: 'Web & Server' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(screen.getByRole('button', { name: 'Desktop' })).toHaveAttribute(
      'aria-pressed',
      'false',
    );

    rerender(
      <FilterToolbar
        repo="mattermost"
        window="30d"
        repos={[
          { value: '', label: 'All Repos' },
          { value: 'mattermost/mattermost', label: 'Web & Server' },
          { value: 'mattermost/mattermost-desktop', label: 'Desktop' },
        ]}
        onRepoChange={noop}
        onWindowChange={noop}
      />,
    );
    expect(screen.getByRole('button', { name: 'Web & Server' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(screen.getByRole('button', { name: 'Desktop' })).toHaveAttribute(
      'aria-pressed',
      'false',
    );
  });

  it('KpiCard renders copy, stretched card link preserving filters, and dashed untracked state', async () => {
    const first = await renderWithTestRouter(
      <KpiCard card={makeCard()} persistentSearch={{ repo: 'mattermost', window: '90d' }} />,
    );
    expect(screen.getByText('68%')).toBeInTheDocument();
    expect(screen.getByText('Oct 61% → Nov 68%')).toBeInTheDocument();
    expect(screen.queryByText('Proposed target')).toBeNull();
    expect(screen.getByText('6 of 10 runs')).toBeInTheDocument();
    const link = screen.getByRole('link', { name: /View details/i });
    expect(link.getAttribute('href')).toContain('/kpi/main-pass');
    expect(link.getAttribute('href')).toContain('repo=mattermost');
    first.unmount();

    const { container } = await renderWithTestRouter(
      <KpiCard
        card={makeCard({
          value: null,
          display_value: '—',
          grade: {
            status: 'not_applicable',
            label: 'Not tracked',
            gap_text: 'No orchestrated runs in window',
            value: null,
            target: 95,
            direction: 'gte',
          },
        })}
      />,
    );
    expect(screen.getByText('Not tracked')).toBeInTheDocument();
    expect(container.querySelector('article')?.className).toContain('border-dashed');
  });

  it('LazyTrendChart renders accessible table fallback inside <details>', async () => {
    render(
      <LazyTrendChart
        title="Weekly pass rate"
        ariaLabel="Weekly pass rate chart"
        series={[{ key: 'main_pass_rate', label: 'Main pass rate', color: '#2563eb' }]}
        data={[
          { label: '2026-11-16', values: { main_pass_rate: 94.5 } },
          { label: '2026-11-23', isPartial: true, values: { main_pass_rate: null } },
        ]}
        targetValue={95}
        targetLabel="95% target"
        tableCaption="Weekly pass rate data table"
      />,
    );

    expect(screen.getByText('View as table')).toBeInTheDocument();
    expect(screen.getByText('2026-11-23')).toBeInTheDocument();
    expect(screen.queryByText(/\(partial\)/)).toBeNull();
    expect(screen.getByText('94.5%')).toBeInTheDocument();
    expect(screen.getByText('—')).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'Weekly pass rate data table' })).toBeInTheDocument();
  });

  it('NoticeBanner deduplicates notices and supports dismissal', () => {
    const onDismiss = vi.fn();
    render(<NoticeBanner notices={['Notice A', 'Notice A', 'Notice B']} onDismiss={onDismiss} />);
    expect(screen.getAllByText('Notice A')).toHaveLength(1);
    expect(screen.getByText('Notice B')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss notice' }));
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it('ScreenshotGallery opens Base UI Dialog lightbox and navigates screenshots', async () => {
    render(
      <ScreenshotGallery
        screenshots={[
          {
            path: 'a.png',
            s3_key: 'reports/1/a.png',
            content_type: 'image/png',
            retry: 0,
            missing: false,
            sequence: 1,
          },
          {
            path: 'b.png',
            s3_key: 'reports/1/b.png',
            content_type: 'image/png',
            retry: 0,
            missing: false,
            sequence: 2,
          },
        ]}
      />,
    );

    fireEvent.click(screen.getByAltText('Screenshot 1'));
    expect(await screen.findByRole('dialog', { name: 'Screenshot viewer' })).toBeInTheDocument();
    expect(screen.getByText('1 / 2')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Next screenshot' }));
    expect(screen.getByText('2 / 2')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('dialog', { name: 'Screenshot viewer' })).not.toBeInTheDocument();
  });

  it('ScreenshotGallery renders safe fallback without /files/undefined when s3_key is missing', async () => {
    const { container } = render(
      <ScreenshotGallery
        screenshots={[
          {
            path: 'missing.png',
            retry: 0,
            missing: true,
            sequence: 1,
          },
        ]}
      />,
    );

    expect(screen.getByLabelText('Screenshot 1 unavailable')).toBeInTheDocument();
    expect(container.querySelector('img[src*="undefined"]')).toBeNull();

    fireEvent.click(screen.getByLabelText('Screenshot 1 unavailable'));
    expect(await screen.findByRole('dialog', { name: 'Screenshot viewer' })).toBeInTheDocument();
    expect(screen.getByText(/Screenshot unavailable \(missing\.png\)/)).toBeInTheDocument();
    expect(document.querySelector('img[src*="undefined"]')).toBeNull();
  });

  it('useCursorPagination prevents history desync on rejected/oversized cursors and supports prevCursor fallback', () => {
    const onCursorChange = vi.fn();
    const { result, rerender } = renderHook(
      ({
        resetKey,
        currentCursor,
        prevCursor,
      }: {
        resetKey: string;
        currentCursor: string | undefined;
        prevCursor?: string | null;
      }) => useCursorPagination(resetKey, currentCursor, onCursorChange, prevCursor),
      {
        initialProps: {
          resetKey: 'k1',
          currentCursor: undefined as string | undefined,
          prevCursor: undefined as string | null | undefined,
        },
      },
    );

    // Oversized cursor (> MAX_CURSOR_LEN) is ignored without calling onCursorChange or mutating history.
    act(() => {
      result.current.goNext('x'.repeat(MAX_CURSOR_LEN + 1));
    });
    expect(onCursorChange).not.toHaveBeenCalled();
    expect(result.current.pageIndex).toBe(0);
    expect(result.current.hasPrevious).toBe(false);

    // If onCursorChange drops/ignores a cursor so currentCursor stays undefined, history stays empty.
    act(() => {
      result.current.goNext('rejected-cursor');
    });
    expect(onCursorChange).toHaveBeenCalledWith('rejected-cursor');
    expect(result.current.pageIndex).toBe(0);
    expect(result.current.hasPrevious).toBe(false);

    // Valid transition advances history once currentCursor updates.
    onCursorChange.mockClear();
    act(() => {
      result.current.goNext('cursor-page-2');
    });
    rerender({ resetKey: 'k1', currentCursor: 'cursor-page-2', prevCursor: 'prev-from-api' });
    expect(result.current.pageIndex).toBe(1);
    expect(result.current.hasPrevious).toBe(true);

    // History takes priority over prevCursor fallback when history is non-empty.
    act(() => {
      result.current.goPrevious();
    });
    expect(onCursorChange).toHaveBeenCalledWith(undefined);
    rerender({ resetKey: 'k1', currentCursor: undefined, prevCursor: null });
    expect(result.current.pageIndex).toBe(0);
    expect(result.current.hasPrevious).toBe(false);

    // Direct load with ?cursor=... and empty history uses prevCursor fallback.
    onCursorChange.mockClear();
    rerender({ resetKey: 'k1', currentCursor: 'direct-page-2', prevCursor: 'prev-from-api' });
    // A deep-linked cursor has no known page index.
    expect(result.current.pageIndex).toBeNull();
    expect(result.current.hasPrevious).toBe(true);
    act(() => {
      result.current.goPrevious();
    });
    expect(onCursorChange).toHaveBeenCalledWith('prev-from-api');

    // Browser Back/Forward resyncs history stack so pageIndex stays aligned.
    rerender({ resetKey: 'k2', currentCursor: undefined, prevCursor: null });
    act(() => {
      result.current.goNext('c-1');
    });
    rerender({ resetKey: 'k2', currentCursor: 'c-1', prevCursor: null });
    act(() => {
      result.current.goNext('c-2');
    });
    rerender({ resetKey: 'k2', currentCursor: 'c-2', prevCursor: 'c-1' });
    expect(result.current.pageIndex).toBe(2);

    // Browser Back to c-1 shrinks history from [undefined, c-1] -> [undefined].
    rerender({ resetKey: 'k2', currentCursor: 'c-1', prevCursor: null });
    expect(result.current.pageIndex).toBe(1);

    // Next from c-1 pushes c-1 cleanly (pageIndex -> 2 instead of 3).
    act(() => {
      result.current.goNext('c-2b');
    });
    rerender({ resetKey: 'k2', currentCursor: 'c-2b', prevCursor: 'c-1' });
    expect(result.current.pageIndex).toBe(2);

    // External navigation to an unknown cursor resets stale stack to [].
    rerender({ resetKey: 'k2', currentCursor: 'c-jump', prevCursor: 'c-prev' });
    expect(result.current.pageIndex).toBeNull();
    expect(result.current.hasPrevious).toBe(true);
  });

  it('H2: a reloaded or shared cursor URL shows only the row range it can know', () => {
    function Harness(props: {
      cursor: string | undefined;
      prevCursor: string | null;
      itemCount: number;
      hasNext: boolean;
    }) {
      const pagination = useCursorPagination('k', props.cursor, vi.fn(), props.prevCursor);
      return (
        <CursorPaginationBar
          itemCount={props.itemCount}
          totalCount={64}
          pageIndex={pagination.pageIndex}
          pageSize={25}
          hasPrevious={pagination.hasPrevious}
          hasNext={props.hasNext}
          onPrevious={pagination.goPrevious}
          onNext={vi.fn()}
        />
      );
    }
    // Reload on page 3 (the last page): the range is anchored to the end.
    const { rerender } = render(
      <Harness cursor="c-3" prevCursor="c-2" itemCount={14} hasNext={false} />,
    );
    expect(screen.getByText('Showing 51–64 of 64')).toBeInTheDocument();
    // Previous via the server's prev cursor lands mid-list: no made-up start row.
    rerender(<Harness cursor="c-2" prevCursor="c-1" itemCount={25} hasNext={true} />);
    expect(screen.getByText('Showing 25 of 64')).toBeInTheDocument();
    // The server marks the first page with prev_cursor === null.
    rerender(<Harness cursor="c-1" prevCursor={null} itemCount={25} hasNext={true} />);
    expect(screen.getByText('Showing 1–25 of 64')).toBeInTheDocument();
  });

  it('H2: Next from a cursor-based first page keeps the known page index', () => {
    const onCursorChange = vi.fn();
    const { result, rerender } = renderHook(
      (props: { cursor: string; prevCursor: string | null }) =>
        useCursorPagination('k', props.cursor, onCursorChange, props.prevCursor),
      { initialProps: { cursor: 'c-1', prevCursor: null as string | null } },
    );
    expect(result.current.pageIndex).toBe(0);
    act(() => {
      result.current.goNext('c-2');
    });
    rerender({ cursor: 'c-2', prevCursor: 'c-1' });
    expect(result.current.pageIndex).toBe(1);
  });

  it('CursorPaginationBar respects disabled states for Previous and Next buttons', () => {
    render(
      <CursorPaginationBar
        itemCount={5}
        totalCount={5}
        pageIndex={0}
        pageSize={25}
        hasPrevious={false}
        hasNext={false}
        onPrevious={vi.fn()}
        onNext={vi.fn()}
      />,
    );
    expect(screen.getByRole('button', { name: 'Previous page' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Next page' })).toBeDisabled();
  });

  it('TopFailuresCard formats rate_per_1k to at most one decimal place while keeping integers compact', async () => {
    const panel = {
      data: {
        items: [
          {
            signature_id: 'sig-1',
            category: 'UI Timeout',
            category_class: 'timeout',
            short_summary: 'Modal wait timed out',
            state: 'Active',
            occurrence_count: 12,
            rate_per_1k: 10.771992818671455,
            trend_direction: 'Rising',
            href: '/kpi/failures/sig-1',
          },
          {
            signature_id: 'sig-2',
            category: 'Network',
            category_class: 'network',
            short_summary: 'API request 502',
            state: 'Active',
            occurrence_count: 5,
            rate_per_1k: 5,
            trend_direction: 'Steady',
            href: '/kpi/failures/sig-2',
          },
          {
            signature_id: 'sig-3',
            category: 'Assertion',
            category_class: 'assertion',
            short_summary: 'Null rate item',
            state: 'New',
            occurrence_count: 2,
            rate_per_1k: null,
            trend_direction: '',
            href: '/kpi/failures/sig-3',
          },
        ],
        total_count: 3,
        href: '/kpi/failures',
      },
      error: null,
    };

    const listView = await renderWithTestRouter(
      <TopFailuresCard
        panel={panel}
        isLoading={false}
        error={null}
        onRetry={vi.fn()}
        persistentSearch={{ window: '30d' }}
      />,
    );
    expect(screen.getByText(/1\.1% of runs · Active · Rising/)).toBeInTheDocument();
    expect(screen.getByText(/0\.5% of runs · Active · Steady/)).toBeInTheDocument();
    expect(screen.queryByText(/10\.7719/)).not.toBeInTheDocument();
    expect(screen.queryByText(/5\.0\/1k/)).not.toBeInTheDocument();
    listView.unmount();

    await renderWithTestRouter(
      <TopFailuresCard
        panel={panel}
        isLoading={false}
        error={null}
        onRetry={vi.fn()}
        persistentSearch={{ window: '30d' }}
        variant="table"
      />,
    );
    expect(screen.getByText(/1\.1% of runs/)).toBeInTheDocument();
    expect(screen.getByText(/0\.5% of runs/)).toBeInTheDocument();
    expect(screen.queryByText(/10\.7719/)).not.toBeInTheDocument();
  });

  it('FilterToolbar capitalizes platforms, sorts lanes deterministically, and omits redundant repo chip', () => {
    render(
      <FilterToolbar
        repo="mattermost/mattermost-mobile"
        window="30d"
        platform="ios"
        lane="zeta-lane"
        platforms={['ios', 'android']}
        lanes={['zeta-lane', 'alpha-lane', 'mid-lane']}
        onRepoChange={vi.fn()}
        onWindowChange={vi.fn()}
        onPlatformChange={vi.fn()}
        onLaneChange={vi.fn()}
      />,
    );

    expect(screen.queryByText(/Repo:/)).toBeNull();

    const platformSelect = screen.getByLabelText('Filter by platform') as HTMLSelectElement;
    expect(Array.from(platformSelect.options).map((o) => o.text)).toEqual([
      'All platforms',
      'Android',
      'iOS',
    ]);

    const laneSelect = screen.getByLabelText('Filter by lane') as HTMLSelectElement;
    expect(Array.from(laneSelect.options).map((o) => o.value)).toEqual([
      '',
      'alpha-lane',
      'mid-lane',
      'zeta-lane',
    ]);
  });

  it('CursorPaginationBar disables Previous on page 1, disables Next on last page, and labels Per page select', () => {
    const onPrevious = vi.fn();
    const onNext = vi.fn();
    render(
      <CursorPaginationBar
        itemCount={3}
        totalCount={3}
        pageIndex={0}
        pageSize={25}
        hasPrevious={false}
        hasNext={true}
        onPrevious={onPrevious}
        onNext={onNext}
        onPageSizeChange={vi.fn()}
      />,
    );

    const prevBtn = screen.getByRole('button', { name: 'Previous page' });
    const nextBtn = screen.getByRole('button', { name: 'Next page' });
    expect(prevBtn).toBeDisabled();
    expect(nextBtn).toBeDisabled();
    expect(screen.getByLabelText('Per page')).toBeInTheDocument();
  });

  it('CursorPaginationBar anchors the Per page select in the viewport when expanding page size', () => {
    const origScrollY = Object.getOwnPropertyDescriptor(window, 'scrollY');
    const scrollBySpy = vi.spyOn(window, 'scrollBy').mockImplementation(() => {});
    Object.defineProperty(window, 'scrollY', { value: 600, configurable: true });
    let currentTop = 500;

    try {
      const onPageSizeChange = vi.fn();
      const { rerender } = render(
        <CursorPaginationBar
          itemCount={25}
          totalCount={100}
          pageIndex={0}
          pageSize={25}
          hasPrevious={false}
          hasNext={true}
          onPrevious={vi.fn()}
          onNext={vi.fn()}
          onPageSizeChange={onPageSizeChange}
        />,
      );

      const select = screen.getByLabelText('Per page') as HTMLSelectElement;
      vi.spyOn(select, 'getBoundingClientRect').mockImplementation(
        () => ({ top: currentTop }) as DOMRect,
      );

      fireEvent.change(select, { target: { value: '50' } });
      expect(onPageSizeChange).toHaveBeenCalledWith(50);
      expect(scrollBySpy).not.toHaveBeenCalled();

      // Re-render with updated pageSize before data resolves (keepPreviousData still at 25 rows)
      rerender(
        <CursorPaginationBar
          itemCount={25}
          totalCount={100}
          pageIndex={0}
          pageSize={50}
          hasPrevious={false}
          hasNext={true}
          onPrevious={vi.fn()}
          onNext={vi.fn()}
          onPageSizeChange={onPageSizeChange}
        />,
      );
      expect(scrollBySpy).not.toHaveBeenCalled();

      // Rows grow from 25 -> 50, pushing the select down by 920px in layout
      currentTop = 1420;
      rerender(
        <CursorPaginationBar
          itemCount={50}
          totalCount={100}
          pageIndex={0}
          pageSize={50}
          hasPrevious={false}
          hasNext={true}
          onPrevious={vi.fn()}
          onNext={vi.fn()}
          onPageSizeChange={onPageSizeChange}
        />,
      );
      expect(scrollBySpy).toHaveBeenCalledWith(0, 920);
    } finally {
      scrollBySpy.mockRestore();
      if (origScrollY) {
        Object.defineProperty(window, 'scrollY', origScrollY);
      } else {
        Object.defineProperty(window, 'scrollY', { value: 0, configurable: true });
      }
    }
  });

  it('DataFreshness singularizes units and supports custom emptyLabel', () => {
    const { rerender } = render(
      <DataFreshness
        computedAt="2026-12-01T09:42:00Z"
        sampleSize={1}
        sampleUnit="verdicts"
        windowValue="30d"
      />,
    );
    expect(screen.getByText('Data as of 09:42 UTC · 1 verdict · last 30 days')).toBeInTheDocument();

    rerender(
      <DataFreshness
        computedAt="2026-12-01T09:42:00Z"
        sampleSize={0}
        emptyLabel="AI triage is not tracked for Desktop"
        windowValue="30d"
      />,
    );
    expect(
      screen.getByText(
        'Data as of 09:42 UTC · AI triage is not tracked for Desktop · last 30 days',
      ),
    ).toBeInTheDocument();
  });

  it('LazyTrendChart duration footnote omits 0% wording', () => {
    render(
      <LazyTrendChart
        title="Weekly duration"
        ariaLabel="Weekly duration chart"
        series={[{ key: 'pr_run_time_p50_ms', label: 'Web & Server', color: '#2563eb' }]}
        data={[{ label: 'Nov 16', isPartial: true, values: { pr_run_time_p50_ms: 600_000 } }]}
        valueUnit="ms"
        tableCaption="Weekly duration table"
      />,
    );
    expect(screen.getByText('Empty weeks appear as gaps.')).toBeInTheDocument();
    expect(screen.queryByText(/0%/)).toBeNull();
  });

  it('computeNicePercentAxis produces clean even ticks instead of fractional defaults', () => {
    expect(computeNicePercentAxis([0.4, 1.2, 2.2])).toEqual({
      domain: [0, 2.5],
      ticks: [0, 0.5, 1, 1.5, 2, 2.5],
    });
    expect(computeNicePercentAxis([64.5, 79.1])).toEqual({
      domain: [0, 80],
      ticks: [0, 20, 40, 60, 80],
    });
  });

  it('SafeTriageMarkdown preserves URL fragments on internal links', async () => {
    const md = [
      '- [With query and fragment](/reports/mattermost/main/abc/e2e?tab=failed#test-123)',
      '- [With fragment only](/kpi/triage#verdicts-table)',
      '- [Without fragment](/kpi/triage?window=30d)',
    ].join('\n');

    await renderWithTestRouter(<SafeTriageMarkdown content={md} />);

    expect(screen.getByRole('link', { name: 'With query and fragment' })).toHaveAttribute(
      'href',
      '/reports/mattermost/main/abc/e2e?tab=failed#test-123',
    );
    expect(screen.getByRole('link', { name: 'With fragment only' })).toHaveAttribute(
      'href',
      '/kpi/triage#verdicts-table',
    );
    expect(screen.getByRole('link', { name: 'Without fragment' })).toHaveAttribute(
      'href',
      '/kpi/triage?window=30d',
    );
  });

  it('GradePill exposes visually hidden status context for value-only labels without duplicating status labels', () => {
    const { container } = render(
      <div>
        <GradePill grade={{ status: 'on_track', label: '96.4%' }} />
        <GradePill grade={{ status: 'at_risk', label: '4m 30s' }} />
        <GradePill grade={{ status: 'off_track', label: '—' }} />
        <GradePill status="on_track" label="On track" />
        <GradePill status="on_track" label="3 on track" />
        <GradePill status="off_track" label="Blocked" />
      </div>,
    );

    const pills = container.querySelectorAll('[data-grade-pill]');
    expect(pills).toHaveLength(6);

    expect(pills[0]?.querySelector('.visually-hidden')).toHaveTextContent('On track:');
    expect(screen.getByText('96.4%')).toBeInTheDocument();

    expect(pills[1]?.querySelector('.visually-hidden')).toHaveTextContent('At risk:');
    expect(screen.getByText('4m 30s')).toBeInTheDocument();

    expect(pills[2]?.querySelector('.visually-hidden')).toHaveTextContent('Off track:');
    expect(screen.getByText('—')).toBeInTheDocument();

    expect(pills[3]?.querySelector('.visually-hidden')).toBeNull();
    expect(pills[4]?.querySelector('.visually-hidden')).toBeNull();
    expect(pills[5]?.querySelector('.visually-hidden')).toBeNull();
  });

  it('PanelBoundary offers Reload page for failed lazy module imports and remounts on non-module retry', () => {
    const spy = vi.spyOn(console, 'error').mockImplementation(() => {});
    const onRetry = vi.fn();
    const onReload = vi.fn();

    function ChunkErrorChild(): React.ReactNode {
      throw new TypeError(
        'Failed to fetch dynamically imported module: /assets/bar_chart_inner.js',
      );
    }

    let shouldThrow = true;
    function TransientErrorChild() {
      if (shouldThrow) {
        throw new Error('Transient render error');
      }
      return <div>Recovered panel content</div>;
    }

    render(
      <div>
        <PanelBoundary title="Weekly chart" onRetry={onRetry} onReload={onReload}>
          <ChunkErrorChild />
        </PanelBoundary>
        <PanelBoundary title="Transient panel" onRetry={onRetry}>
          <TransientErrorChild />
        </PanelBoundary>
        <PanelBoundary
          title="Query panel"
          error={{ code: 'UPSTREAM', message: 'Query failed', timed_out: false }}
          onRetry={onRetry}
          onReload={onReload}
        >
          <div>Query child</div>
        </PanelBoundary>
      </div>,
    );

    const reloadBtn = screen.getByRole('button', { name: /Reload page/i });
    fireEvent.click(reloadBtn);
    expect(onReload).toHaveBeenCalledTimes(1);
    expect(onRetry).not.toHaveBeenCalled();

    shouldThrow = false;
    const retryButtons = screen.getAllByRole('button', { name: /Retry/i });
    expect(retryButtons).toHaveLength(2);
    fireEvent.click(retryButtons[0]!);
    expect(screen.getByText('Recovered panel content')).toBeInTheDocument();
    expect(onRetry).toHaveBeenCalledTimes(1);

    fireEvent.click(retryButtons[1]!);
    expect(onRetry).toHaveBeenCalledTimes(2);
    spy.mockRestore();
  });

  it('useCursorPagination preserves pageIndex across browser Back and Forward', () => {
    const onCursorChange = vi.fn();
    const { result, rerender } = renderHook(
      (props: {
        resetKey: string;
        currentCursor: string | undefined;
        prevCursor?: string | null;
      }) =>
        useCursorPagination(props.resetKey, props.currentCursor, onCursorChange, props.prevCursor),
      {
        initialProps: {
          resetKey: 'k1',
          currentCursor: undefined as string | undefined,
          prevCursor: null as string | null | undefined,
        },
      },
    );

    expect(result.current.pageIndex).toBe(0);

    act(() => {
      result.current.goNext('cursor-a');
    });
    rerender({ resetKey: 'k1', currentCursor: 'cursor-a', prevCursor: null });
    expect(result.current.pageIndex).toBe(1);

    act(() => {
      result.current.goNext('cursor-b');
    });
    rerender({ resetKey: 'k1', currentCursor: 'cursor-b', prevCursor: 'cursor-a' });
    expect(result.current.pageIndex).toBe(2);

    // Browser Back to cursor-a
    rerender({ resetKey: 'k1', currentCursor: 'cursor-a', prevCursor: null });
    expect(result.current.pageIndex).toBe(1);

    // Browser Forward back to cursor-b preserves pageIndex === 2
    rerender({ resetKey: 'k1', currentCursor: 'cursor-b', prevCursor: 'cursor-a' });
    expect(result.current.pageIndex).toBe(2);

    // Browser Back all the way to page 1 (undefined), then Forward to cursor-a and cursor-b
    rerender({ resetKey: 'k1', currentCursor: undefined, prevCursor: null });
    expect(result.current.pageIndex).toBe(0);
    expect(result.current.hasPrevious).toBe(false);

    rerender({ resetKey: 'k1', currentCursor: 'cursor-a', prevCursor: null });
    expect(result.current.pageIndex).toBe(1);

    rerender({ resetKey: 'k1', currentCursor: 'cursor-b', prevCursor: 'cursor-a' });
    expect(result.current.pageIndex).toBe(2);
  });

  it('WorstFirstLanesCard keeps null lane values last in both ascending and descending sorts', async () => {
    const panel = {
      data: {
        perfect_lanes_count: 0,
        total_lanes_count: 3,
        items: [
          {
            repository: 'mattermost/mattermost',
            display_name: 'Web & Server',
            stage: 'main',
            lane: 'e2e-measured-low',
            value: 62.5,
            display_value: '62.5%',
            runs_count: 10,
            passed_count: 6,
            failed_count: 4,
            is_low_sample: false,
            is_perfect: false,
            is_orchestrated: true,
            grade: {
              status: 'off_track' as const,
              label: 'Off track',
              gap_text: '',
              value: 62.5,
              target: 95,
              direction: 'gte' as const,
            },
          },
          {
            repository: 'mattermost/mattermost',
            display_name: 'Web & Server',
            stage: 'main',
            lane: 'e2e-missing',
            value: null,
            display_value: '—',
            runs_count: 0,
            passed_count: 0,
            failed_count: 0,
            is_low_sample: true,
            is_perfect: false,
            is_orchestrated: true,
            grade: {
              status: 'not_applicable' as const,
              label: 'Too few runs',
              gap_text: '',
              value: null,
              target: 95,
              direction: 'gte' as const,
            },
          },
          {
            repository: 'mattermost/mattermost',
            display_name: 'Web & Server',
            stage: 'main',
            lane: 'e2e-measured-high',
            value: 98.0,
            display_value: '98.0%',
            runs_count: 20,
            passed_count: 20,
            failed_count: 0,
            is_low_sample: false,
            is_perfect: false,
            is_orchestrated: true,
            grade: {
              status: 'on_track' as const,
              label: 'On track',
              gap_text: '',
              value: 98.0,
              target: 95,
              direction: 'gte' as const,
            },
          },
        ],
        unorchestrated_repos: [],
      },
      error: null,
    };

    const { container } = await renderWithTestRouter(
      <WorstFirstLanesCard
        panel={panel}
        isLoading={false}
        error={null}
        onRetry={vi.fn()}
        title="Worst-first lanes"
        subtitle="By pass rate"
        mode="repo"
        persistentSearch={{ window: '30d' }}
      />,
    );

    const sortBtn = screen.getByRole('button', { name: 'Pass rate' });
    const rowLaneOrder = () =>
      Array.from(container.querySelectorAll('tbody tr')).map(
        (tr) => tr.querySelector('td a')?.textContent ?? '',
      );

    // Click once -> descending (numeric columns default to desc first; null must remain last)
    await act(async () => {
      fireEvent.click(sortBtn);
    });
    expect(rowLaneOrder()).toEqual(['e2e-measured-high', 'e2e-measured-low', 'e2e-missing']);

    // Click again -> ascending (null must still remain last)
    await act(async () => {
      fireEvent.click(sortBtn);
    });
    expect(rowLaneOrder()).toEqual(['e2e-measured-low', 'e2e-measured-high', 'e2e-missing']);
  });
});

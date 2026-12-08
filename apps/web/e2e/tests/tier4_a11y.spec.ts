import AxeBuilder from '@axe-core/playwright';
import type { Page } from '@playwright/test';
import {
  REPOS,
  ROUTES,
  SEEDED_IDS,
  expect,
  test,
  toggleTheme,
  HAS_REAL_SPA,
} from '../fixtures/kpi_harness.ts';

const A11Y_ROUTES: readonly { name: string; path: string }[] = [
  { name: 'overview', path: ROUTES.KPI_OVERVIEW },
  {
    name: 'repo-mobile',
    path: `${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}`,
  },
  { name: 'main-pass', path: ROUTES.KPI_MAIN_PASS },
  { name: 'first-try', path: ROUTES.KPI_FIRST_TRY },
  { name: 'run-time', path: ROUTES.KPI_RUN_TIME },
  { name: 'false-red', path: ROUTES.KPI_FALSE_RED },
  { name: 'flaky-index', path: ROUTES.KPI_FLAKY },
  { name: 'test-detail', path: `${ROUTES.KPI_TESTS}/${SEEDED_IDS.TESTS.FLAKY_ONGOING}` },
  { name: 'triage-index', path: ROUTES.KPI_TRIAGE },
  {
    name: 'triage-detail',
    path: `${ROUTES.KPI_TRIAGE}/${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A}`,
  },
  { name: 'failures-index', path: ROUTES.KPI_FAILURES },
  {
    name: 'failure-detail',
    path: `${ROUTES.KPI_FAILURES}/${SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1}`,
  },
];

const MOCK_A11Y_ROUTES: readonly { name: string; path: string }[] = [
  { name: 'overview', path: ROUTES.KPI_OVERVIEW },
  { name: 'false-red', path: ROUTES.KPI_FALSE_RED },
];

const THEMES = ['light', 'dark'] as const;

type AxePage = ConstructorParameters<typeof AxeBuilder>[0]['page'];

async function runWcagScan(
  page: Page,
  contextLabel: string,
  failOnAnyViolation = false,
): Promise<void> {
  const results = await new AxeBuilder({ page: page as unknown as AxePage })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .analyze();

  if (failOnAnyViolation) {
    expect(
      results.violations,
      `[${contextLabel}] WCAG AA axe violations: ${JSON.stringify(
        results.violations.map((v) => ({
          id: v.id,
          impact: v.impact,
          nodes: v.nodes.length,
        })),
      )}`,
    ).toEqual([]);
    return;
  }

  const severe = results.violations.filter(
    (v) => v.impact === 'critical' || v.impact === 'serious',
  );
  const contrast = results.violations.filter((v) => v.id === 'color-contrast');

  expect(
    severe,
    `[${contextLabel}] Critical/serious axe violations: ${JSON.stringify(
      severe.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.length })),
    )}`,
  ).toEqual([]);

  expect(
    contrast,
    `[${contextLabel}] WCAG AA color-contrast violations: ${JSON.stringify(
      contrast.map((v) => ({ id: v.id, nodes: v.nodes.map((n) => n.html) })),
    )}`,
  ).toEqual([]);
}

async function assertKeyboardFocusProgress(
  page: Page,
  steps: number,
  checkFocusRing: boolean,
): Promise<void> {
  const distinctDomIndices = new Set<number>();
  const landmarks = new Set<string>();

  for (let i = 0; i < steps; i += 1) {
    await page.keyboard.press('Tab');
    const active = await page.evaluate((shouldVerifyRing) => {
      const el = document.activeElement;
      if (!el || el === document.body || el === document.documentElement) {
        return null;
      }
      const cs = window.getComputedStyle(el);
      const outlineWidth = Number.parseFloat(cs.outlineWidth || '0');
      const hasOutline =
        cs.outlineStyle !== 'none' &&
        Number.isFinite(outlineWidth) &&
        outlineWidth >= 1 &&
        cs.outlineColor !== 'rgba(0, 0, 0, 0)';
      const focusedBoxShadow = cs.boxShadow;
      let hasFocusBoxShadow = false;

      if (
        shouldVerifyRing &&
        !hasOutline &&
        focusedBoxShadow !== 'none' &&
        focusedBoxShadow !== '' &&
        el instanceof HTMLElement
      ) {
        el.blur();
        const unfocusedBoxShadow = window.getComputedStyle(el).boxShadow;
        el.focus({ preventScroll: true });
        hasFocusBoxShadow = focusedBoxShadow !== unfocusedBoxShadow;
      }

      const domIndex = Array.from(document.querySelectorAll('*')).indexOf(el);
      const landmark = el.closest('header') ? 'header' : el.closest('main') ? 'main' : 'other';

      return {
        domIndex,
        landmark,
        tag: el.tagName.toLowerCase(),
        text: (el.textContent ?? '').trim().slice(0, 30),
        hasVisibleRing: hasOutline || hasFocusBoxShadow,
      };
    }, checkFocusRing);

    if (active) {
      distinctDomIndices.add(active.domIndex);
      landmarks.add(active.landmark);
      if (checkFocusRing) {
        expect(
          active.hasVisibleRing,
          `Focused element ${active.tag}("${active.text}") must display a visible focus ring`,
        ).toBe(true);
      }
    }
  }

  expect(
    distinctDomIndices.size,
    'Tab traversal must move focus across at least 4 distinct interactive elements',
  ).toBeGreaterThanOrEqual(4);
  expect(
    landmarks.has('header') && landmarks.has('main'),
    `Tab traversal must reach both header and main controls, reached: ${[...landmarks].join(', ')}`,
  ).toBe(true);
}

async function disableTransitions(page: Page): Promise<void> {
  await page.addStyleTag({
    content: `
      *, *::before, *::after {
        animation-duration: 0s !important;
        animation-delay: 0s !important;
        transition-duration: 0s !important;
        caret-color: transparent !important;
      }
    `,
  });
}

test.describe('Tier 4 — Mock-Harness WCAG AA & Keyboard Sanity Checks', () => {
  test.beforeEach(() => {
    test.skip(HAS_REAL_SPA, 'Mock-harness only');
  });

  for (const route of MOCK_A11Y_ROUTES) {
    test(`axe WCAG AA zero critical/serious/contrast violations on mock ${route.name} (light & dark)`, async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(route.path);
      await expect(page.getByText(/Data as of/)).toBeVisible();

      for (const theme of THEMES) {
        await toggleTheme(page, theme);
        await runWcagScan(page, `mock:${route.name}:${theme}`);
      }
    });
  }

  test('keyboard Tab traversal moves cleanly across mock harness header and card links', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await expect(page.locator('#cards a.panel')).toHaveCount(5);
    await assertKeyboardFocusProgress(page, 8, false);
  });
});

test.describe('Tier 4 — Full WCAG AA, Non-Color Indicators & Keyboard Navigation (Real React SPA)', () => {
  test.beforeEach(() => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');
  });

  for (const route of A11Y_ROUTES) {
    test(`axe WCAG AA scan passes on ${route.name} (${route.path}) in light & dark modes`, async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(route.path);
      await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
      await expect(page.getByText(/Data as of/)).toBeVisible();
      await disableTransitions(page);

      for (const theme of THEMES) {
        await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: theme });
        await toggleTheme(page, theme);
        await runWcagScan(page, `${route.name}:${theme}`, true);
      }
    });
  }

  test('non-color status pills include word + icon and chart series use distinct stroke-dasharray', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
    await expect(page.getByText(/Data as of/)).toBeVisible();

    const pills = page.locator('main [data-grade-pill], main [role="status"]').filter({
      hasText: /On track|At risk|Off track|Too few runs|Not tracked/i,
    });
    const pillCount = await pills.count();
    expect(pillCount).toBeGreaterThanOrEqual(5);
    for (let i = 0; i < Math.min(pillCount, 5); i += 1) {
      const pill = pills.nth(i);
      await expect(pill.locator('svg').first()).toBeVisible();
    }

    // Wait for lazy-loaded Recharts SVG line curves inside the weekly trend chart to mount
    const trendChartFigure = page.locator('main figure[aria-label*="weekly trend" i]').first();
    await expect(trendChartFigure).toBeVisible();
    await expect(
      trendChartFigure.locator('svg .recharts-line-curve, svg path.recharts-curve').first(),
    ).toBeVisible();

    // Weekly trend chart series lines must each use a distinct dash pattern (excluding grid & reference lines)
    const dashAudit = await trendChartFigure.evaluate((figureEl) => {
      let seriesEls = Array.from(
        figureEl.querySelectorAll(
          'svg .recharts-line-curve, svg .recharts-area-curve, svg .recharts-bar-rectangle, svg path.recharts-curve',
        ),
      ).filter(
        (el) => !el.closest('.recharts-cartesian-grid') && !el.closest('.recharts-reference-line'),
      );

      if (seriesEls.length === 0) {
        seriesEls = Array.from(figureEl.querySelectorAll('svg path[stroke]')).filter(
          (el) =>
            !el.closest('.recharts-cartesian-grid') && !el.closest('.recharts-reference-line'),
        );
      }

      const patterns = new Set(
        seriesEls.map((el) => {
          const raw = el.getAttribute('stroke-dasharray');
          return raw && raw.trim() !== '' && raw.trim() !== 'none' ? raw.trim() : 'solid';
        }),
      );

      return {
        seriesCount: seriesEls.length,
        distinctPatternCount: patterns.size,
        patterns: [...patterns],
      };
    });

    expect(
      dashAudit.seriesCount,
      'Expected rendered chart series elements in weekly trend chart on Overview',
    ).toBeGreaterThan(0);
    expect(
      dashAudit.distinctPatternCount,
      `Expected ${dashAudit.seriesCount} distinct dash patterns for ${dashAudit.seriesCount} visible series, got ${dashAudit.distinctPatternCount}: ${dashAudit.patterns.join(', ')}`,
    ).toBe(dashAudit.seriesCount);
  });

  test('keyboard-only Tab focus rings, <details> Enter toggle, and Command+K / Escape flow', async ({
    page,
    gotoKpi,
  }) => {
    for (const theme of THEMES) {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
      await expect(page.getByText(/Data as of/)).toBeVisible();
      await toggleTheme(page, theme);
      await assertKeyboardFocusProgress(page, 18, true);
    }

    // <details> "View as table" Enter toggle
    const summary = page.locator('main details > summary', { hasText: /View as table/i }).first();
    const details = summary.locator('..');
    await summary.focus();
    await page.keyboard.press('Enter');
    await expect(details).toHaveAttribute('open', '');
    await page.keyboard.press('Enter');
    await expect(details).not.toHaveAttribute('open', '');

    // Command+K / Escape + ArrowDown + Enter navigation
    await page.keyboard.press('Control+k');
    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();

    await page.keyboard.press('Meta+k');
    await expect(dialog).toBeVisible();
    await dialog.locator('input').first().fill('MM-T4786_7');
    await expect(dialog.getByText(/MM-T4786_7/).first()).toBeVisible();
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`/kpi/tests/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`));
  });
});

import type { Page } from '@playwright/test';
import {
  NOW_ISO,
  REPOS,
  ROUTES,
  SEEDED_IDS,
  VIEWPORTS,
  expect,
  test,
  toggleTheme,
} from '../fixtures/kpi_harness.ts';

const HAS_REAL_SPA = Boolean(process.env.TSIO_BASE_URL) || process.env.TSIO_E2E_MODE === 'live';

const VISUAL_VIEWS: readonly { name: string; path: string }[] = [
  { name: 'overview', path: ROUTES.KPI_OVERVIEW },
  {
    name: 'repo-mobile',
    path: `${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}`,
  },
  { name: 'main-pass', path: ROUTES.KPI_MAIN_PASS },
  { name: 'first-try', path: ROUTES.KPI_FIRST_TRY },
  { name: 'false-red', path: ROUTES.KPI_FALSE_RED },
  { name: 'run-time', path: ROUTES.KPI_RUN_TIME },
  { name: 'flaky', path: ROUTES.KPI_FLAKY },
  { name: 'test-detail', path: `${ROUTES.KPI_TESTS}/${SEEDED_IDS.TESTS.FLAKY_ONGOING}` },
  { name: 'failures', path: ROUTES.KPI_FAILURES },
  {
    name: 'failure-detail',
    path: `${ROUTES.KPI_FAILURES}/${SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1}`,
  },
  { name: 'triage', path: ROUTES.KPI_TRIAGE },
];

const THEMES = ['light', 'dark'] as const;

async function prepareDeterministicVisualState(page: Page, theme: 'light' | 'dark'): Promise<void> {
  await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: theme });
  await toggleTheme(page, theme);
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
  await page.evaluate(async () => {
    await document.fonts.ready;
  });
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
}

test.describe('Tier 4 — Visual Determinism Setup (Mock Harness Verification)', () => {
  test('freezes NOW_ISO clock, reduced-motion CSS, and light/dark theme readiness on mock harness', async ({
    page,
    gotoKpi,
  }) => {
    await page.setViewportSize(VIEWPORTS.desktop);
    await page.clock.install({ time: new Date(NOW_ISO) });
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await expect(page.getByText(/Data as of/)).toBeVisible();

    for (const theme of THEMES) {
      await prepareDeterministicVisualState(page, theme);
      const frozenIso = await page.evaluate(() => new Date().toISOString());
      expect(frozenIso.startsWith('2026-11-30T09:42:')).toBe(true);
    }
  });
});

test.describe('Tier 4 — 11x2 Light/Dark Visual Snapshots (Real React SPA)', () => {
  test.beforeEach(() => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');
  });

  for (const view of VISUAL_VIEWS) {
    for (const theme of THEMES) {
      test(`visual snapshot: ${view.name}-${theme} at 1440x900`, async ({
        page,
        e2eMode,
        gotoKpi,
      }) => {
        await page.setViewportSize(VIEWPORTS.desktop);
        await page.clock.install({ time: new Date(NOW_ISO) });
        await gotoKpi(view.path);
        await expect(page.getByText(/Data as of/)).toBeVisible();
        await prepareDeterministicVisualState(page, theme);

        const maskLocators =
          e2eMode === 'live'
            ? [page.locator('[data-testid="data-freshness"], time, [data-relative-time]')]
            : [];

        await expect(page).toHaveScreenshot(`${view.name}-${theme}.png`, {
          fullPage: true,
          animations: 'disabled',
          maxDiffPixelRatio: 0.01,
          mask: maskLocators,
        });
      });
    }
  }
});

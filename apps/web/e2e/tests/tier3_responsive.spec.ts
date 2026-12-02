import type { Page } from '@playwright/test';
import {
  REPOS,
  ROUTES,
  SEEDED_IDS,
  VIEWPORTS,
  assertNoElementOverlap,
  assertNoHorizontalOverflow,
  expect,
  test,
  toggleTheme,
} from '../fixtures/kpi_harness.ts';

const HAS_REAL_SPA = Boolean(process.env.TSIO_BASE_URL) || process.env.TSIO_E2E_MODE === 'live';

const ALL_12_KPI_ROUTES: readonly { name: string; path: string }[] = [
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

const MOCK_HARNESS_ROUTES: readonly { name: string; path: string }[] = [
  { name: 'overview', path: ROUTES.KPI_OVERVIEW },
  { name: 'false-red', path: ROUTES.KPI_FALSE_RED },
  { name: 'flaky-index', path: ROUTES.KPI_FLAKY },
  { name: 'triage-index', path: ROUTES.KPI_TRIAGE },
  { name: 'failures-index', path: ROUTES.KPI_FAILURES },
];

const RESPONSIVE_VIEWPORTS = [
  { name: 'desktop', size: VIEWPORTS.desktop },
  { name: 'tablet', size: VIEWPORTS.tablet },
  { name: 'mobile', size: VIEWPORTS.mobile },
] as const;

const THEMES = ['light', 'dark'] as const;

/**
 * Supplements kpi_harness.ts assertNoElementOverlap by closing two gaps noted in E2E-1/E2E-3:
 * 1. CSS `overflow-y: auto` without `overflow-x: hidden` computes `overflowX: 'auto'`, causing
 *    `findScrollAncestor` to skip horizontal viewport-clipping checks inside vertical containers.
 * 2. Inside `overflow-x: auto` / `[data-scroll-container]` table wrappers when `scrollLeft === 0`,
 *    children starting at `rect.left < containerRect.left - 1` are unreachable in LTR.
 * 3. Wide `<table>` elements must sit inside a bounded horizontal scroll container.
 */
async function assertScrollableContainersClean(page: Page): Promise<void> {
  const violations = await page.evaluate(() => {
    const issues: string[] = [];
    const innerWidth = window.innerWidth;

    function isVisible(el: Element): boolean {
      const cs = window.getComputedStyle(el);
      if (cs.display === 'none' || cs.visibility === 'hidden' || cs.opacity === '0') {
        return false;
      }
      const r = el.getBoundingClientRect();
      return r.width > 0 && r.height > 0;
    }

    function hasExplicitHorizontalIntent(el: Element): boolean {
      if (el.hasAttribute('data-scroll-container')) {
        return true;
      }
      if (el.classList.contains('overflow-x-auto') || el.classList.contains('overflow-x-scroll')) {
        return true;
      }
      const inlineOverflowX = (el as HTMLElement).style?.overflowX;
      return inlineOverflowX === 'auto' || inlineOverflowX === 'scroll';
    }

    function hasVerticalScrollIntent(el: Element, cs: CSSStyleDeclaration): boolean {
      if (el.getAttribute('role') === 'dialog') {
        return true;
      }
      if (el.classList.contains('overflow-y-auto') || el.classList.contains('overflow-y-scroll')) {
        return true;
      }
      const inlineOverflowY = (el as HTMLElement).style?.overflowY;
      if (inlineOverflowY === 'auto' || inlineOverflowY === 'scroll') {
        return true;
      }
      return (
        (cs.overflowY === 'auto' || cs.overflowY === 'scroll') &&
        !hasExplicitHorizontalIntent(el) &&
        el.scrollHeight > el.clientHeight + 1
      );
    }

    // 1. Wide tables must be wrapped in an overflow-x scroll container bounded inside viewport
    const tables = Array.from(document.querySelectorAll('table'));
    for (const table of tables) {
      if (!isVisible(table)) {
        continue;
      }
      const tr = table.getBoundingClientRect();
      if (
        tr.right > innerWidth + 1 ||
        table.scrollWidth > (table.parentElement?.clientWidth ?? innerWidth) + 1
      ) {
        let cur: Element | null = table.parentElement;
        let foundWrapper: Element | null = null;
        while (cur && cur !== document.body && cur !== document.documentElement) {
          const cs = window.getComputedStyle(cur);
          if (
            cur.hasAttribute('data-scroll-container') ||
            cs.overflowX === 'auto' ||
            cs.overflowX === 'scroll'
          ) {
            foundWrapper = cur;
            break;
          }
          cur = cur.parentElement;
        }
        if (!foundWrapper) {
          issues.push(
            `Wide <table> (width=${tr.width.toFixed(1)}, scrollWidth=${table.scrollWidth}) lacks overflow-x scroll container`,
          );
        } else {
          const wr = foundWrapper.getBoundingClientRect();
          if (wr.left < -1 || wr.right > innerWidth + 1) {
            issues.push(
              `Table scroll container [${wr.left.toFixed(1)}, ${wr.right.toFixed(1)}] exceeds viewport [0, ${innerWidth}]`,
            );
          }
        }
      }
    }

    // 2. Vertical scroll containers (overflow-y: auto|scroll) that aren't intentional horizontal
    // scrollers must not horizontally overflow or clip non-table interactive children outside viewport
    const allContainers = Array.from(
      document.querySelectorAll('div, section, aside, nav, [role="dialog"]'),
    );
    for (const container of allContainers) {
      if (!isVisible(container)) {
        continue;
      }
      const cs = window.getComputedStyle(container);
      const isIntentionalHorizontal =
        hasExplicitHorizontalIntent(container) ||
        (container.querySelector('table') !== null &&
          !container.closest('[role="dialog"]') &&
          !hasVerticalScrollIntent(container, cs));
      const isVerticalScroll =
        !isIntentionalHorizontal &&
        (hasVerticalScrollIntent(container, cs) ||
          cs.overflowY === 'auto' ||
          cs.overflowY === 'scroll');

      if (isVerticalScroll) {
        const cr = container.getBoundingClientRect();
        if (container.scrollWidth > container.clientWidth + 2) {
          issues.push(
            `Vertical scroll container <${container.tagName.toLowerCase()}> overflows horizontally (scrollWidth=${container.scrollWidth} > clientWidth=${container.clientWidth})`,
          );
        }
        const children = container.querySelectorAll('a, button, input, select, [role="tab"]');
        for (const child of children) {
          if (!isVisible(child)) {
            continue;
          }
          const inExemptTableWrapper =
            child.closest('table') !== null ||
            (() => {
              let p: Element | null = child.parentElement;
              while (p && p !== container) {
                if (hasExplicitHorizontalIntent(p)) {
                  return true;
                }
                p = p.parentElement;
              }
              return false;
            })();
          if (inExemptTableWrapper) {
            continue;
          }
          const r = child.getBoundingClientRect();
          if (
            r.left < Math.max(-1, cr.left - 1) ||
            r.right > Math.min(innerWidth + 1, cr.right + 1)
          ) {
            issues.push(
              `Child <${child.tagName.toLowerCase()}>("${(child.textContent ?? '').trim().slice(0, 24)}") clipped horizontally inside vertical scroll container`,
            );
          }
        }
      }

      // 3. Horizontal scroll containers at scrollLeft === 0 must not left-clip children
      if (
        (cs.overflowX === 'auto' ||
          cs.overflowX === 'scroll' ||
          hasExplicitHorizontalIntent(container)) &&
        container.scrollLeft === 0
      ) {
        const cr = container.getBoundingClientRect();
        const children = container.querySelectorAll('a, button, th, td');
        for (const child of children) {
          if (!isVisible(child)) {
            continue;
          }
          const r = child.getBoundingClientRect();
          if (r.left < cr.left - 1) {
            issues.push(
              `Left-clipped child <${child.tagName.toLowerCase()}>(${r.left.toFixed(1)} < container ${cr.left.toFixed(1)}) at scrollLeft=0`,
            );
          }
        }
      }
    }

    return issues;
  });

  expect(violations, `Scrollable container layout violations: ${violations.join('; ')}`).toEqual(
    [],
  );
}

async function auditRouteResponsiveMatrix(page: Page, routePath: string): Promise<void> {
  for (const vp of RESPONSIVE_VIEWPORTS) {
    await page.setViewportSize(vp.size);
    await page.goto(routePath, { waitUntil: 'domcontentloaded' });
    await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
    await expect(page.getByText(/Data as of/)).toBeVisible();

    for (const theme of THEMES) {
      await toggleTheme(page, theme);
      await assertNoHorizontalOverflow(page);
      await assertNoElementOverlap(page);
      await assertScrollableContainersClean(page);
    }
  }
}

test.describe('Tier 3 — Mock-Harness Responsive & Theme Layout Audit', () => {
  for (const route of MOCK_HARNESS_ROUTES) {
    test(`zero overflow/overlap across 1440/1024/390 light+dark on mock ${route.name}`, async ({
      page,
    }) => {
      await auditRouteResponsiveMatrix(page, route.path);
    });
  }
});

test.describe('Tier 3 — Full 12-Route Responsive, Scroll-Container & Portal Audit (Real React SPA)', () => {
  test.beforeEach(() => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');
  });

  for (const route of ALL_12_KPI_ROUTES) {
    test(`zero overflow, overlap, and scroll clipping on ${route.name} across 1440/1024/390 × light/dark`, async ({
      page,
    }) => {
      await auditRouteResponsiveMatrix(page, route.path);
    });
  }

  test('open command palette portal ([role="dialog"]) fits cleanly across desktop/tablet/mobile', async ({
    page,
    gotoKpi,
  }) => {
    test.slow();
    for (const vp of RESPONSIVE_VIEWPORTS) {
      await page.setViewportSize(vp.size);
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
      await expect(page.getByText(/Data as of/)).toBeVisible();

      for (const theme of THEMES) {
        await toggleTheme(page, theme);
        await page.keyboard.press('Control+k');
        const dialog = page.getByRole('dialog');
        await expect(dialog).toBeVisible();
        await dialog.locator('input').first().fill('MM-T');

        await assertNoHorizontalOverflow(page);
        await assertNoElementOverlap(
          page,
          '[role="dialog"] h1, [role="dialog"] h2, [role="dialog"] h3, [role="dialog"] p, [role="dialog"] a[href], [role="dialog"] button, [role="dialog"] input, [role="dialog"] select, [role="dialog"] [role="option"], [role="dialog"] [cmdk-item], [role="dialog"] [cmdk-group-heading], [cmdk-root] [cmdk-item], [cmdk-root] [cmdk-group-heading]',
        );
        await assertScrollableContainersClean(page);

        await page.keyboard.press('Escape');
        await expect(dialog).toBeHidden();
      }
    }
  });
});

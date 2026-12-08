import type { Page } from '@playwright/test';
import { REPOS, ROUTES, SEEDED_IDS, expect, test, HAS_REAL_SPA } from '../fixtures/kpi_harness.ts';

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

interface TraversalCollectors {
  pageErrors: string[];
  consoleErrors: string[];
  badResponses: string[];
}

function attachTraversalCollectors(page: Page): TraversalCollectors {
  const collectors: TraversalCollectors = {
    pageErrors: [],
    consoleErrors: [],
    badResponses: [],
  };

  page.on('pageerror', (err) => {
    collectors.pageErrors.push(err.message);
  });

  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      collectors.consoleErrors.push(msg.text());
    }
  });

  page.on('response', (res) => {
    const reqUrl = new URL(res.url());
    const currentUrl = page.url();
    const baseOrigin = currentUrl && currentUrl !== 'about:blank' ? new URL(currentUrl).origin : '';
    if (baseOrigin && reqUrl.origin !== baseOrigin) {
      return;
    }
    if (res.status() === 404 || res.status() >= 500) {
      collectors.badResponses.push(`${res.status()} ${reqUrl.pathname}${reqUrl.search}`);
    }
  });

  return collectors;
}

function assertCleanCollectors(c: TraversalCollectors): void {
  expect(c.pageErrors, `pageerror: ${c.pageErrors.join('; ')}`).toEqual([]);
  expect(c.consoleErrors, `console.error: ${c.consoleErrors.join('; ')}`).toEqual([]);
  expect(c.badResponses, `HTTP 404/5xx: ${c.badResponses.join('; ')}`).toEqual([]);
}

async function waitSettled(page: Page): Promise<void> {
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
  await expect(page.getByText(/Data as of/)).toBeVisible();
}

function normalizeSameOriginTarget(rawHref: string, origin: string): string {
  const u = new URL(rawHref, origin);
  const sortedParams = new URLSearchParams([...u.searchParams.entries()].sort());
  const qs = sortedParams.toString();
  return qs ? `${u.pathname}?${qs}` : u.pathname;
}

async function traverseRouteClickables(page: Page, routePath: string): Promise<void> {
  const collectors = attachTraversalCollectors(page);
  await page.goto(routePath, { waitUntil: 'domcontentloaded' });
  await waitSettled(page);

  const origin = new URL(page.url()).origin;

  // Phase A: External link validation without leaving origin
  const externalLinks = await page.evaluate((baseOrigin) => {
    const anchors = Array.from(document.querySelectorAll('a[href]'));
    return anchors
      .filter((a) => {
        const style = window.getComputedStyle(a);
        const r = a.getBoundingClientRect();
        return (
          style.display !== 'none' && style.visibility !== 'hidden' && r.width > 0 && r.height > 0
        );
      })
      .map((a) => ({
        href: a.getAttribute('href') ?? '',
        target: a.getAttribute('target') ?? '',
        rel: a.getAttribute('rel') ?? '',
      }))
      .filter((item) => {
        try {
          return new URL(item.href, baseOrigin).origin !== baseOrigin;
        } catch {
          return true;
        }
      });
  }, origin);

  for (const ext of externalLinks) {
    expect(ext.href, 'External link must use https://').toMatch(/^https:\/\//);
    if (ext.target === '_blank') {
      expect(ext.rel, 'External _blank link must include noopener').toContain('noopener');
    }
  }

  // Phase B: <details><summary> toggles + non-destructive [role="tab"] / <button> controls
  const summaryCount = await page.locator('main details > summary:visible').count();
  for (let i = 0; i < summaryCount; i += 1) {
    const summary = page.locator('main details > summary:visible').nth(i);
    const parentDetails = summary.locator('..');
    await summary.click();
    await expect(parentDetails).toHaveAttribute('open', '');
    await summary.click();
    await expect(parentDetails).not.toHaveAttribute('open', '');
  }

  const tabCount = await page.locator('main [role="tab"]:visible').count();
  for (let i = 0; i < tabCount; i += 1) {
    const tab = page.locator('main [role="tab"]:visible').nth(i);
    await tab.click();
    await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
  }

  const maxButtonsPerRoute = 25;
  const destructiveButtonRe = /create\s+jira|dismiss|delete|remove|logout|sign\s*out/i;
  const buttonLocator = page.locator(
    'header button:not([aria-label*="Live updates"]):visible, nav button:visible, main button:visible',
  );
  const buttonLimit = Math.min(await buttonLocator.count(), maxButtonsPerRoute);
  for (let i = 0; i < buttonLimit; i += 1) {
    if (i >= (await buttonLocator.count())) {
      break;
    }
    const btn = buttonLocator.nth(i);
    if (await btn.isDisabled()) {
      continue;
    }
    const label = (
      (await btn.innerText().catch(() => '')) ||
      (await btn.getAttribute('aria-label').catch(() => '')) ||
      ''
    ).trim();
    if (destructiveButtonRe.test(label)) {
      continue;
    }

    const beforeUrl = page.url();
    await btn.click();

    await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);

    const openDialog = page.locator('[role="dialog"]:visible');
    const openPortal = page.locator(
      '[data-base-ui-portal] [data-open], [data-base-ui-portal] [data-ending-style]',
    );
    if ((await openDialog.count()) > 0 || (await openPortal.count()) > 0) {
      await page.keyboard.press('Escape');
      await expect(openDialog).toHaveCount(0);
      await expect(openPortal).toHaveCount(0);
    }

    await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);

    if (page.url() !== beforeUrl) {
      const mainText = await page.locator('main').textContent();
      expect(
        (mainText ?? '').trim().length,
        `Empty <main> after clicking button "${label}"`,
      ).toBeGreaterThan(10);
      expect(mainText ?? '', `404 fallback rendered after clicking button "${label}"`).not.toMatch(
        /Page not found/i,
      );
      await page.goto(routePath, { waitUntil: 'domcontentloaded' });
      await waitSettled(page);
    }
  }

  // Restore original route before Phase C
  await page.goto(routePath, { waitUntil: 'domcontentloaded' });
  await waitSettled(page);

  // Phase C: Deduplicated same-origin <a href> navigation traversal
  const rawLinks = await page.evaluate((baseOrigin) => {
    const anchors = Array.from(
      document.querySelectorAll(
        'header nav a[href], nav[aria-label*="KPI"] a[href], nav[aria-label*="Breadcrumb"] a[href], main a[href]',
      ),
    );
    const results: string[] = [];
    for (const a of anchors) {
      const style = window.getComputedStyle(a);
      const r = a.getBoundingClientRect();
      if (
        style.display === 'none' ||
        style.visibility === 'hidden' ||
        r.width <= 0 ||
        r.height <= 0
      ) {
        continue;
      }
      const href = a.getAttribute('href') ?? '';
      if (!href || href.startsWith('#') || href.startsWith('javascript:')) {
        continue;
      }
      try {
        const parsed = new URL(href, baseOrigin);
        if (parsed.origin === baseOrigin) {
          results.push(href);
        }
      } catch {
        // Ignore unparseable hrefs; let assertion catch if needed
      }
    }
    return results;
  }, origin);

  const seenNormalized = new Set<string>();
  const uniqueHrefs: string[] = [];
  for (const href of rawLinks) {
    const key = normalizeSameOriginTarget(href, origin);
    if (!seenNormalized.has(key)) {
      seenNormalized.add(key);
      uniqueHrefs.push(href);
    }
  }

  for (const href of uniqueHrefs) {
    await page.goto(routePath, { waitUntil: 'domcontentloaded' });
    await waitSettled(page);

    const escapedHref = href.replace(/\\/g, '\\\\').replace(/"/g, '\\"');
    const link = page.locator(`a[href="${escapedHref}"]:visible`).first();
    if ((await link.count()) === 0) {
      continue;
    }
    const beforeNormalized = normalizeSameOriginTarget(page.url(), origin);
    const targetNormalized = normalizeSameOriginTarget(href, origin);
    const expectedNormalized = targetNormalized.startsWith('/kpi/prs')
      ? targetNormalized.replace(/^\/kpi\/prs(?=\?|$)/, '/kpi/false-red')
      : targetNormalized;
    await link.click();
    if (expectedNormalized !== beforeNormalized) {
      await expect
        .poll(
          () => {
            const current = new URL(page.url(), origin);
            return current.origin === origin
              ? normalizeSameOriginTarget(page.url(), origin)
              : `CROSS_ORIGIN:${current.origin}`;
          },
          { timeout: 5000 },
        )
        .toBe(expectedNormalized);
      await page.waitForLoadState('domcontentloaded');
    }
    expect(new URL(page.url(), origin).origin, `Link ${href} navigated off-origin`).toBe(origin);
    await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
    await page.evaluate(
      () => new Promise<void>((resolve) => requestAnimationFrame(() => setTimeout(resolve, 0))),
    );
    const mainText = await page.locator('main').textContent();
    expect((mainText ?? '').trim().length, `Empty <main> after clicking ${href}`).toBeGreaterThan(
      10,
    );
    expect(mainText ?? '', `404 fallback rendered for ${href}`).not.toMatch(/Page not found/i);
  }

  assertCleanCollectors(collectors);
}

test.describe('Tier 3 — Mock-Harness Clickable Element Traversal', () => {
  for (const route of MOCK_HARNESS_ROUTES) {
    test(`traverses all visible clickables cleanly on mock ${route.name} (${route.path})`, async ({
      page,
    }) => {
      test.slow();
      await traverseRouteClickables(page, route.path);
    });
  }
});

test.describe('Tier 3 — Full 12-Route Clickable Element Traversal (Real React SPA)', () => {
  test.beforeEach(() => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');
  });

  for (const route of ALL_12_KPI_ROUTES) {
    test(`traverses all clickable elements on ${route.name} (${route.path}) with 0 404/5xx/errors`, async ({
      page,
    }) => {
      test.slow();
      await traverseRouteClickables(page, route.path);
    });
  }
});

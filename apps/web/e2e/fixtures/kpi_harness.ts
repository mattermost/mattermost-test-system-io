import { test as base, expect, type Page } from '@playwright/test';
import {
  FIXTURE_PROFILES,
  NOW_ISO,
  PROPOSED_TARGETS,
  REPOS,
  REPO_LABELS,
  ROUTES,
  SEEDED_IDS,
  TARGET_DISPLAY_TEXT,
  VIEWPORTS,
  type FixtureProfile,
  type TargetConfigEntry,
} from './constants.ts';
import { dispatchMockRequest } from './router.ts';

export {
  FIXTURE_PROFILES,
  NOW_ISO,
  PROPOSED_TARGETS,
  REPOS,
  REPO_LABELS,
  ROUTES,
  SEEDED_IDS,
  TARGET_DISPLAY_TEXT,
  VIEWPORTS,
  expect,
};
export type { FixtureProfile, TargetConfigEntry };

export interface KpiFixtures {
  e2eMode: 'mock' | 'live';
  activeProfile: FixtureProfile;
  useProfile: (profile: FixtureProfile) => Promise<void>;
  gotoKpi: (path: string) => Promise<void>;
}

const INTERCEPTED_PREFIXES = [
  '/api/v1/kpi/',
  '/api/v1/reports/',
  '/api/v1/config',
  '/api/v1/info',
] as const;

function shouldInterceptPath(pathname: string): boolean {
  if (pathname === ROUTES.KPI_PRS_LEGACY || pathname === `${ROUTES.KPI_PRS_LEGACY}/`) {
    return true;
  }
  return INTERCEPTED_PREFIXES.some((prefix) =>
    prefix.endsWith('/') ? pathname.startsWith(prefix) : pathname === prefix,
  );
}

async function attachMockRoutes(page: Page, profile: FixtureProfile): Promise<void> {
  await page.route('**/*', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (!shouldInterceptPath(url.pathname)) {
      await route.continue();
      return;
    }

    const dispatched = dispatchMockRequest({
      method: req.method(),
      urlPath: url.pathname,
      searchParams: url.searchParams,
      headers: req.headers(),
      defaultProfile: profile,
    });

    if (!dispatched) {
      await route.continue();
      return;
    }

    await route.fulfill({
      status: dispatched.status,
      headers: dispatched.headers,
      body: dispatched.body,
    });
  });
}

export const E2E_MODE: 'mock' | 'live' = process.env.TSIO_E2E_MODE === 'live' ? 'live' : 'mock';
export const HAS_REAL_SPA = E2E_MODE === 'live' || Boolean(process.env.TSIO_BASE_URL?.trim());
export const USES_MOCK_SERVER = E2E_MODE === 'mock' && !process.env.TSIO_BASE_URL?.trim();

export const test = base.extend<KpiFixtures>({
  e2eMode: async ({ baseURL: _baseURL }, use) => {
    await use(E2E_MODE);
  },

  activeProfile: [
    async ({ page, e2eMode }, use) => {
      const currentProfile: FixtureProfile = 'seeded-90d';

      if (e2eMode === 'mock') {
        await attachMockRoutes(page, currentProfile);
      }

      await use(currentProfile);
    },
    { auto: true },
  ],

  useProfile: async ({ page, e2eMode }, use) => {
    await use(async (profile: FixtureProfile) => {
      if (e2eMode !== 'mock') {
        return;
      }
      await page.unroute('**/*');
      await page.setExtraHTTPHeaders({ 'x-tsio-fixture-profile': profile });
      await attachMockRoutes(page, profile);
    });
  },

  gotoKpi: async ({ page, activeProfile: _unused }, use) => {
    await use(async (path: string) => {
      await page.goto(path, { waitUntil: 'domcontentloaded' });
    });
  },
});

export async function assertNoHorizontalOverflow(page: Page): Promise<void> {
  const metrics = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    innerWidth: window.innerWidth,
  }));
  expect(
    metrics.scrollWidth,
    `Horizontal overflow detected: scrollWidth=${metrics.scrollWidth} > innerWidth=${metrics.innerWidth}`,
  ).toBeLessThanOrEqual(metrics.innerWidth + 1);
}

export async function assertNoElementOverlap(
  page: Page,
  selector = 'header nav a, header button, main h1, main .panel, main [role="alert"], main [role="status"], main a[href], main button, main [role="tab"], main input, main select, main th, main td',
): Promise<void> {
  const result = await page.evaluate((sel) => {
    function findScrollAncestor(el: Element): Element | null {
      let cur: Element | null = el.parentElement;
      while (cur && cur !== document.body && cur !== document.documentElement) {
        if (cur.hasAttribute('data-scroll-container')) {
          return cur;
        }
        const cs = window.getComputedStyle(cur);
        if (cs.overflowX === 'auto' || cs.overflowX === 'scroll') {
          return cur;
        }
        cur = cur.parentElement;
      }
      return null;
    }

    const els = Array.from(document.querySelectorAll(sel));
    const visibleBoxes: Array<{
      index: number;
      tag: string;
      text: string;
      el: Element;
      rect: {
        left: number;
        top: number;
        right: number;
        bottom: number;
        width: number;
        height: number;
      };
    }> = [];

    for (let i = 0; i < els.length; i += 1) {
      const el = els[i];
      if (!el) {
        continue;
      }
      const style = window.getComputedStyle(el);
      if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') {
        continue;
      }
      const closedDetails = el.closest('details:not([open])');
      if (closedDetails && !el.closest('summary')) {
        continue;
      }
      const r = el.getBoundingClientRect();
      if (r.width <= 0 || r.height <= 0) {
        continue;
      }
      visibleBoxes.push({
        index: i,
        tag: el.tagName.toLowerCase(),
        text: (el.textContent ?? '').trim().slice(0, 40),
        el,
        rect: {
          left: r.left,
          top: r.top,
          right: r.right,
          bottom: r.bottom,
          width: r.width,
          height: r.height,
        },
      });
    }

    const overlaps: string[] = [];
    const clipped: string[] = [];
    const innerWidth = window.innerWidth;

    for (const box of visibleBoxes) {
      const scrollAncestor = findScrollAncestor(box.el);
      if (scrollAncestor) {
        const sr = scrollAncestor.getBoundingClientRect();
        if (sr.left < -1 || sr.right > innerWidth + 1) {
          clipped.push(
            `${box.tag}("${box.text}") scroll-container=[${sr.left.toFixed(1)}, ${sr.right.toFixed(1)}] outside [0, ${innerWidth}]`,
          );
        }
      } else if (box.rect.left < -1 || box.rect.right > innerWidth + 1) {
        clipped.push(
          `${box.tag}("${box.text}") rect=[${box.rect.left.toFixed(1)}, ${box.rect.right.toFixed(1)}] outside [0, ${innerWidth}]`,
        );
      }
    }

    for (let i = 0; i < visibleBoxes.length; i += 1) {
      const a = visibleBoxes[i]!;
      for (let j = i + 1; j < visibleBoxes.length; j += 1) {
        const b = visibleBoxes[j]!;
        // Ignore intentionally nested ancestor-descendant pairs
        if (a.el.contains(b.el) || b.el.contains(a.el)) {
          continue;
        }
        const overlapX = Math.min(a.rect.right, b.rect.right) - Math.max(a.rect.left, b.rect.left);
        const overlapY = Math.min(a.rect.bottom, b.rect.bottom) - Math.max(a.rect.top, b.rect.top);
        if (overlapX > 2 && overlapY > 2) {
          overlaps.push(
            `${a.tag}("${a.text}") overlaps ${b.tag}("${b.text}") by ${overlapX.toFixed(1)}x${overlapY.toFixed(1)}px`,
          );
        }
      }
    }

    return { overlaps, clipped };
  }, selector);

  expect(result.clipped, `Viewport clipping detected: ${result.clipped.join('; ')}`).toEqual([]);
  expect(result.overlaps, `Element overlap detected: ${result.overlaps.join('; ')}`).toEqual([]);
}

export async function toggleTheme(page: Page, theme: 'light' | 'dark'): Promise<void> {
  const ariaLabel = theme === 'dark' ? 'Switch to Dark theme' : 'Switch to Light theme';
  const btn = page.getByRole('button', { name: ariaLabel });
  if ((await btn.count()) > 0) {
    await btn.first().click();
  } else {
    await page.evaluate((nextTheme) => {
      localStorage.setItem('theme', nextTheme);
      document.documentElement.classList.remove('light', 'dark');
      document.documentElement.classList.add(nextTheme);
    }, theme);
  }
  await page.emulateMedia({ colorScheme: theme });
  const hasClass = await page.evaluate(
    (expected) => document.documentElement.classList.contains(expected),
    theme,
  );
  expect(hasClass, `Expected <html> to contain class "${theme}"`).toBe(true);
}

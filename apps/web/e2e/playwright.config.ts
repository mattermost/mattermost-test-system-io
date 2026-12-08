import { defineConfig, devices } from '@playwright/test';

const mode = process.env.TSIO_E2E_MODE === 'live' ? 'live' : 'mock';
const mockPort = process.env.TSIO_MOCK_PORT || '4173';
const explicitBaseUrl = process.env.TSIO_BASE_URL?.trim();
// Live mode (`npm run test:live`) expects a seeded-90d target at TSIO_BASE_URL:
//   1. Start Go harness: TSIO_KPI_LIVE_SERVER=1 go test -tags=e2e -run TestKpiRedesignLiveServer ./tests/e2e/kpi_redesign
//   2. Export TSIO_BASE_URL=<printed URL>
//   3. Run: npm run test:live
if (mode === 'live' && !explicitBaseUrl) {
  throw new Error('TSIO_BASE_URL must be set when TSIO_E2E_MODE=live');
}
const baseURL = explicitBaseUrl || `http://127.0.0.1:${mockPort}`;

export default defineConfig({
  testDir: './tests',
  snapshotPathTemplate: '{testDir}/{testFilePath}-snapshots/{arg}-{projectName}{ext}',
  fullyParallel: true,
  forbidOnly: Boolean(process.env.CI),
  retries: process.env.CI ? 1 : 0,
  workers: process.env.CI ? 2 : undefined,
  timeout: 30_000,
  expect: {
    timeout: 10_000,
  },
  reporter: [['list'], ['html', { open: 'never' }]],
  use: {
    baseURL,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    viewport: { width: 1440, height: 900 },
    colorScheme: 'light',
  },
  projects: [
    {
      name: 'desktop-light',
      use: {
        ...devices['Desktop Chrome'],
        viewport: { width: 1440, height: 900 },
        colorScheme: 'light',
      },
    },
  ],
  webServer:
    mode === 'mock' && !explicitBaseUrl
      ? {
          command: 'node ./fixtures/mock_server.ts',
          url: `${baseURL}/health`,
          reuseExistingServer: !process.env.CI,
          timeout: 15_000,
          env: {
            TSIO_MOCK_PORT: mockPort,
          },
        }
      : undefined,
});

import { defineConfig, devices } from '@playwright/test';

const e2ePort = process.env.E2E_PORT || '18080';
const baseURL = process.env.PLAYWRIGHT_BASE_URL || `http://127.0.0.1:${e2ePort}`;
const keepAllArtifacts = process.env.KEEP_VIDEO === 'true' || process.env.PLAYWRIGHT_KEEP_ALL === 'true';
const outputDir = process.env.PLAYWRIGHT_OUTPUT_DIR || 'test-results';
const reportDir = process.env.PLAYWRIGHT_REPORT_DIR || 'playwright-report';

export default defineConfig({
  testDir: './e2e',
  snapshotPathTemplate: '{testDir}/__screenshots__/{arg}-{projectName}{ext}',
  fullyParallel: false,
  workers: 1,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: [
    ['list'],
    ['html', { outputFolder: reportDir, open: 'never' }],
  ],
  outputDir,
  use: {
    baseURL,
    trace: keepAllArtifacts ? 'on' : 'retain-on-failure',
    screenshot: keepAllArtifacts ? 'on' : 'only-on-failure',
    video: keepAllArtifacts ? 'on' : 'retain-on-failure',
  },
  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
    },
  ],
  webServer: process.env.PLAYWRIGHT_BASE_URL
    ? undefined
    : {
        command: './scripts/start-e2e-server.sh',
        url: `${baseURL}/healthz`,
        reuseExistingServer: false,
        timeout: 60_000,
        stdout: 'pipe',
        stderr: 'pipe',
      },
});

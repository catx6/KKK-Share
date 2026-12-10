import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
  testDir: './tests',
  fullyParallel: false,
  workers: 1,
  timeout: 90_000,
  use: {
    ...devices['Desktop Chrome'],
    baseURL: process.env.SHARE_TEST_URL || 'http://localhost:8080',
    headless: true,
    launchOptions: process.env.SHARE_CHROMIUM ? { executablePath: process.env.SHARE_CHROMIUM } : {},
  },
});

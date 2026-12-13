import { defineConfig } from "@playwright/test";

export default defineConfig({
  testDir: "./e2e",
  timeout: 45_000,
  expect: { timeout: 8_000 },
  use: {
    actionTimeout: 8000,
    browserName: "chromium",
    launchOptions: { executablePath: process.env.HIVE_CHROMIUM },
    viewport: { width: 1440, height: 900 },
    screenshot: "only-on-failure",
    trace: "retain-on-failure",
  },
});

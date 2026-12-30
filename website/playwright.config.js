import { defineConfig } from "@playwright/test";
export default defineConfig({
  use: {
    baseURL: process.env.TEST_URL || "http://127.0.0.1:4327",
    channel: process.env.CHROME_CHANNEL || "chrome",
    launchOptions: { chromiumSandbox: true },
    reducedMotion: "reduce",
  },
  workers: 1,
  timeout: 30000,
  expect: { timeout: 10000 },
});

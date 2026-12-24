import { defineConfig, devices } from "@playwright/test";

const API_PORT = 8099;
const WEB_PORT = 3199;
const env = {
  NEXT_PUBLIC_API_URL: `http://localhost:${API_PORT}/api/v1`,
  NEXT_PUBLIC_SITE_URL: `http://localhost:${WEB_PORT}`,
  NEXT_TELEMETRY_DISABLED: "1",
};

// Runs the production build against a stub API, so no backend, database or AI key is needed.
export default defineConfig({
  testDir: "./e2e",
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [["github"], ["list"]] : "list",
  use: {
    baseURL: `http://localhost:${WEB_PORT}`,
    locale: "pt-BR",
    trace: "retain-on-failure",
  },
  projects: [
    { name: "desktop", use: { ...devices["Desktop Chrome"] } },
    { name: "mobile", use: { ...devices["Pixel 7"] } },
  ],
  webServer: [
    {
      command: "node e2e/stub-api.mjs",
      url: `http://localhost:${API_PORT}/api/v1/health`,
      env: { PORT: String(API_PORT), WEB_ORIGIN: `http://localhost:${WEB_PORT}` },
    },
    {
      command: `npm run build && npm run start -- -p ${WEB_PORT}`,
      url: `http://localhost:${WEB_PORT}`,
      env,
      timeout: 180_000,
    },
  ],
});

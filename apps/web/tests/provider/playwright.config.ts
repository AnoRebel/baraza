import { defineConfig, devices } from "@playwright/test";

/*
 * Signing in through a provider, which needs a server with one.
 *
 * Started by TestSigningInThroughAProviderInBrowsers of the server, which has a
 * provider of its own beside it and says where it is. Apart from the other
 * checks, since the server those run against has none.
 */
export default defineConfig({
  testDir: ".",
  testMatch: /sign-in\.check\.ts/,
  outputDir: "../../test-results/provider",
  workers: 1,
  timeout: 60_000,
  reporter: "line",
  use: { baseURL: process.env.BARAZA_TEST_URL, trace: "retain-on-failure" },
  projects: [
    { name: "chromium", use: { ...devices["Desktop Chrome"] } },
    { name: "firefox", use: { ...devices["Desktop Firefox"] } },
    { name: "webkit", use: { ...devices["Desktop Safari"] } },
  ],
});
